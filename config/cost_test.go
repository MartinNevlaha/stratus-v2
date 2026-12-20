package config

import (
	"math"
	"strings"
	"testing"
)

func TestValidateCostConfig(t *testing.T) {
	for _, ok := range []CostConfig{
		{},
		{SessionUSD: 10000, FlowUSD: 10000, FiveHourPercent: 100},
		{SessionUSD: 7.5, FlowUSD: 0.01, FiveHourPercent: 1},
	} {
		if err := ValidateCostConfig(ok); err != nil {
			t.Errorf("ValidateCostConfig(%+v) = %v, want ok", ok, err)
		}
	}
	for name, c := range map[string]struct {
		cfg CostConfig
		msg string
	}{
		"session -1":       {CostConfig{SessionUSD: -1}, "session_usd"},
		"session 10000.01": {CostConfig{SessionUSD: 10000.01}, "session_usd"},
		"session NaN":      {CostConfig{SessionUSD: math.NaN()}, "session_usd"},
		"flow -1":          {CostConfig{FlowUSD: -1}, "flow_usd"},
		"flow 10000.01":    {CostConfig{FlowUSD: 10000.01}, "flow_usd"},
		"flow Inf":         {CostConfig{FlowUSD: math.Inf(1)}, "flow_usd"},
		"percent -1":       {CostConfig{FiveHourPercent: -1}, "five_hour_percent"},
		"percent 101":      {CostConfig{FiveHourPercent: 101}, "five_hour_percent"},
	} {
		err := ValidateCostConfig(c.cfg)
		if err == nil || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s: ValidateCostConfig(%+v) = %v, want an error naming %s", name, c.cfg, err, c.msg)
		}
	}
}

func TestLoad_CostDefaultIsOff(t *testing.T) {
	if got := Default().Cost; got != (CostConfig{}) {
		t.Errorf("Default().Cost = %+v, want all thresholds off", got)
	}
	cfg := loadWithJSON(t, `{"cost":{"session_usd":10,"flow_usd":30,"five_hour_percent":80}}`)
	if got := cfg.Cost; got != (CostConfig{SessionUSD: 10, FlowUSD: 30, FiveHourPercent: 80}) {
		t.Errorf("loaded cost = %+v", got)
	}
}
