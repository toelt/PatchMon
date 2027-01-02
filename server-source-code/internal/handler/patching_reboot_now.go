package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

const MinRebootNowAgentVersion = "2.4.0"

const (
	rebootResultMessageType = "reboot_result"
	rebootStatusStarted     = "started"
	rebootStatusRefused     = "refused"
	rebootStatusUnknown     = "unknown"

	auditEventHostReboot     = "host_reboot"
	rebootAuditWriteTimeout  = 5 * time.Second
	rebootRequestSendTimeout = 5 * time.Second

	msgRebootUnsupportedOS = "Rebooting from PatchMon is not supported on this operating system"
	msgRebootOldAgent      = "Update the PatchMon agent on this host to v" + MinRebootNowAgentVersion + " or later to reboot it from PatchMon"
	msgRebootNotConnected  = "The agent on this host is not connected"
	msgRebootPatchRun      = "A patch run is queued or in progress on this host. Wait for it to finish, or cancel it, before rebooting."
	msgRebootPending       = "Another reboot request for this host is still waiting for an answer"
	msgRebootNoAnswer      = "The agent did not answer in time. The host may still reboot."
)

var rebootAnswerWait = 25 * time.Second

type rebootReply struct {
	RequestID string `json:"request_id"`
	Status    string `json:"status"`
	Reason    string `json:"reason"`
}

type rebootWaiter struct {
	requestID string
	reply     chan rebootReply
}

type RebootReplies struct {
	mu      sync.Mutex
	waiting map[string]rebootWaiter
}

func NewRebootReplies() *RebootReplies {
	return &RebootReplies{waiting: make(map[string]rebootWaiter)}
}

func (r *RebootReplies) expect(apiID, requestID string) (reply <-chan rebootReply, done func(), ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, pending := r.waiting[apiID]; pending {
		return nil, nil, false
	}
	waiter := rebootWaiter{requestID: requestID, reply: make(chan rebootReply, 1)}
	r.waiting[apiID] = waiter
	return waiter.reply, func() {
		r.mu.Lock()
		delete(r.waiting, apiID)
		r.mu.Unlock()
	}, true
}

func (r *RebootReplies) Deliver(apiID string, msg []byte) {
	var reply rebootReply
	if err := json.Unmarshal(msg, &reply); err != nil {
		return
	}
	if reply.Status != rebootStatusStarted && reply.Status != rebootStatusRefused {
		return
	}
	r.mu.Lock()
	waiter, pending := r.waiting[apiID]
	r.mu.Unlock()
	if !pending || waiter.requestID != reply.RequestID {
		return
	}
	select {
	case waiter.reply <- reply:
	default:
	}
}

func (h *PatchingHandler) SetRebootDependencies(replies *RebootReplies, audit *store.AuditLogsStore) {
	h.rebootReplies = replies
	h.audit = audit
}

func rebootNowUnsupportedReason(host *models.Host) string {
	switch {
	case minRebootAfterPatchAgentVersion(host) == "":
		return msgRebootUnsupportedOS
	case !agentVersionAtLeast(host, MinRebootNowAgentVersion):
		return msgRebootOldAgent
	}
	return ""
}

type rebootOutcome struct {
	httpStatus int
	status     string
	message    string
}

func refusedReboot(httpStatus int, reason string) rebootOutcome {
	return rebootOutcome{httpStatus: httpStatus, status: rebootStatusRefused, message: reason}
}

func (h *PatchingHandler) RebootHost(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), rebootAnswerWait)
	defer cancel()
	hostID := chi.URLParam(r, "hostId")
	if !isValidPatchUUID(hostID) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid host ID"})
		return
	}
	if h.registry == nil || h.rebootReplies == nil {
		JSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Agent registry unavailable"})
		return
	}
	host, err := h.hosts.GetByID(ctx, hostID)
	if err != nil || host == nil {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Host not found"})
		return
	}
	outcome := h.requestReboot(ctx, host)
	h.recordReboot(r, host, outcome)
	if outcome.status == rebootStatusRefused {
		JSON(w, outcome.httpStatus, map[string]string{"error": outcome.message})
		return
	}
	JSON(w, outcome.httpStatus, map[string]string{"status": outcome.status, "message": outcome.message})
}

func (h *PatchingHandler) requestReboot(ctx context.Context, host *models.Host) rebootOutcome {
	if reason := rebootNowUnsupportedReason(host); reason != "" {
		return refusedReboot(http.StatusBadRequest, reason)
	}
	if !h.registry.IsConnected(host.ApiID) {
		return refusedReboot(http.StatusConflict, msgRebootNotConnected)
	}
	active, err := h.hosts.HasActivePatchRun(ctx, host.ID)
	if err != nil {
		h.log.Error("reboot: active patch run check failed", "host_id", host.ID, "error", err)
		return refusedReboot(http.StatusInternalServerError, "Failed to check for active patch runs")
	}
	if active {
		return refusedReboot(http.StatusConflict, msgRebootPatchRun)
	}
	requestID := uuid.NewString()
	reply, done, ok := h.rebootReplies.expect(host.ApiID, requestID)
	if !ok {
		return refusedReboot(http.StatusConflict, msgRebootPending)
	}
	defer done()
	msg, err := json.Marshal(map[string]string{"type": "reboot_host", "request_id": requestID})
	if err != nil {
		h.log.Error("reboot: failed to encode the request", "host_id", host.ID, "error", err)
		return refusedReboot(http.StatusInternalServerError, "Failed to send the reboot request")
	}
	if err := h.registry.SendMessageWithTimeout(host.ApiID, websocket.TextMessage, msg, rebootRequestSendTimeout); err != nil {
		h.log.Warn("reboot: failed to send the request", "host_id", host.ID, "error", err)
		if errors.Is(err, agentregistry.ErrNotConnected) {
			return refusedReboot(http.StatusConflict, msgRebootNotConnected)
		}
		return refusedReboot(http.StatusBadGateway, "Failed to send the reboot request")
	}
	select {
	case answer := <-reply:
		if answer.Status == rebootStatusStarted {
			return rebootOutcome{httpStatus: http.StatusOK, status: rebootStatusStarted, message: "The host is rebooting"}
		}
		return refusedReboot(http.StatusConflict, "The agent refused the reboot: "+truncateReason(answer.Reason))
	case <-ctx.Done():
		return rebootOutcome{httpStatus: http.StatusAccepted, status: rebootStatusUnknown, message: msgRebootNoAnswer}
	}
}

func (h *PatchingHandler) recordReboot(r *http.Request, host *models.Host, outcome rebootOutcome) {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	h.log.Info("reboot requested from the host page", "host_id", host.ID, "user_id", userID, "result", outcome.status, "message", outcome.message)
	if h.audit == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), rebootAuditWriteTimeout)
	defer cancel()
	entry := newAuditEntry(r, auditEventHostReboot, userID, "", outcome.status == rebootStatusStarted, map[string]any{
		"host_id":   host.ID,
		"host_name": host.FriendlyName,
		"result":    outcome.status,
		"message":   outcome.message,
	})
	if err := h.audit.Record(ctx, entry); err != nil {
		h.log.Error("reboot: audit write failed", "host_id", host.ID, "user_id", userID, "error", err)
	}
}
