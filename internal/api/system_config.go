package api

import (
	"context"
	"strconv"
)

const settingQuickConnect = "QuickConnectAvailable"

// quickConnectEnabled reports whether the QuickConnect flow is on: the
// runtime setting (POST /System/Configuration) wins over the command-line
// default.
func (s *Server) quickConnectEnabled() bool {
	switch s.qcOverride.Load() {
	case 1:
		return true
	case 2:
		return false
	}
	return !s.cfg.QuickConnectDisabled
}

// loadRuntimeSettings reads the persisted runtime settings at startup.
func (s *Server) loadRuntimeSettings() {
	if v, ok, err := s.store.GetSetting(context.Background(), settingServerName); err == nil && ok {
		s.setServerName(v)
	}
	if v, ok, err := s.store.GetSetting(context.Background(), settingQuickConnect); err == nil && ok {
		if b, err := strconv.ParseBool(v); err == nil {
			s.setQuickConnect(b)
		}
	}
}

func (s *Server) setQuickConnect(on bool) {
	if on {
		s.qcOverride.Store(1)
	} else {
		s.qcOverride.Store(2)
	}
}
