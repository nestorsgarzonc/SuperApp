package gateway

import (
	"time"

	"superapp/api-gateway/internal/loginguard"
)

func setNow(s *loginguard.Memory, now func() time.Time) { loginguard.SetNowForTest(s, now) }
