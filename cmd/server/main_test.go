package main

import (
	"testing"
	"time"
)

func TestFlowControlConfigFromEnv(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    float64
		wantErr bool
	}{
		{name: "default", want: 5},
		{name: "override", value: "0.5", want: 0.5},
		{name: "zero disables the wait", value: "0", want: 0},
		{name: "negative", value: "-1", wantErr: true},
		{name: "not a number", value: "fast", wantErr: true},
		{name: "nan", value: "NaN", wantErr: true},
		{name: "positive infinity", value: "+Inf", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("FLOW_HIGH_STAGNATION_DURATION_MIN", tt.value)

			got, err := flowControlConfigFromEnv()

			if tt.wantErr {
				if err == nil {
					t.Fatal("flowControlConfigFromEnv() error = nil, want an error")
				}

				return
			}

			if err != nil {
				t.Fatalf("flowControlConfigFromEnv() error = %v", err)
			}

			if got.HighStagnationDurationMin != tt.want {
				t.Errorf("HighStagnationDurationMin = %v, want %v", got.HighStagnationDurationMin, tt.want)
			}
		})
	}
}

func TestObservationCycleIntervalFromEnv(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    time.Duration
		wantErr bool
	}{
		{name: "default", want: 30 * time.Second},
		{name: "override", value: "1s", want: time.Second},
		{name: "zero", value: "0", wantErr: true},
		{name: "negative", value: "-1s", wantErr: true},
		{name: "not a duration", value: "fast", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("OBSERVATION_CYCLE_INTERVAL", tt.value)

			got, err := observationCycleIntervalFromEnv()

			if tt.wantErr {
				if err == nil {
					t.Fatal("observationCycleIntervalFromEnv() error = nil, want an error")
				}

				return
			}

			if err != nil {
				t.Fatalf("observationCycleIntervalFromEnv() error = %v", err)
			}

			if got != tt.want {
				t.Errorf("interval = %v, want %v", got, tt.want)
			}
		})
	}
}
