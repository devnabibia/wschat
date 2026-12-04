package main

import (
	"encoding/json"
	"testing"
	"strings"
)

func TestParseCallSignal(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		ok   bool
	}{
		{"offer", `{"kind":"offer","call_id":"call_12345678","payload":{"type":"offer","sdp":"v=0"}}`, true},
		{"answer", `{"kind":"answer","call_id":"call_12345678","payload":{"type":"answer","sdp":"v=0"}}`, true},
		{"ice", `{"kind":"ice","call_id":"call_12345678","payload":{"candidate":"candidate:1"}}`, true},
		{"hangup", `{"kind":"hangup","call_id":"call_12345678"}`, true},
		{"unknown kind", `{"kind":"delete","call_id":"call_12345678","payload":{}}`, false},
		{"invalid call id", `{"kind":"hangup","call_id":"bad id"}`, false},
		{"missing payload", `{"kind":"offer","call_id":"call_12345678"}`, false},
		{"null payload", `{"kind":"ice","call_id":"call_12345678","payload":null}`, false},
		{"oversized", `{"kind":"hangup","call_id":"call_12345678","padding":"` + strings.Repeat("a", 3500) + `"}`, false},
		{"invalid json", `{"kind":`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, ok := parseCallSignal(json.RawMessage(tt.raw))
			if ok != tt.ok {
				t.Fatalf("parseCallSignal() ok = %v, want %v", ok, tt.ok)
			}
		})
	}
}
