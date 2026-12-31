UPDATE alert_config SET alert_delay_seconds = NULL, updated_at = CURRENT_TIMESTAMP WHERE alert_type = 'host_down' AND alert_delay_seconds = 120;
