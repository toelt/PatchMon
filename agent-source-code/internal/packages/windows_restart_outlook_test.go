package packages

import (
	"strings"
	"testing"
)

func TestRestartOutlook(t *testing.T) {
	tests := []struct {
		reboot bool
		stage  string
		want   string
	}{
		{false, "completed", "does not restart"},
		{true, "completed", "restarts the host after this run"},
		{true, "failed", "the run did not complete"},
		{true, "cancelled", "the run did not complete"},
	}
	for _, tc := range tests {
		if got := restartOutlook(tc.reboot, tc.stage); !strings.Contains(got, tc.want) {
			t.Errorf("restartOutlook(%t, %q) = %q, want %q", tc.reboot, tc.stage, got, tc.want)
		}
	}
}
