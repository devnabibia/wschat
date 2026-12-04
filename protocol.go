package main

import (
	"encoding/json"
	"regexp"
)

// Client -> server
//
//	{"type":"subscribe","topic":"room1"}
//	{"type":"unsubscribe","topic":"room1"}
//	{"type":"publish","topic":"room1","data":"hello"}
//	{"type":"who"}                      -> list of online users
type Inbound struct {
	Type  string          `json:"type"`
	Topic string          `json:"topic,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}

// CallSignal is the bounded signaling envelope relayed only inside an
// authenticated private conversation. SDP and ICE data remain opaque to WSChat.
type CallSignal struct {
	Kind    string          `json:"kind"`
	CallID  string          `json:"call_id"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

var validCallID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}package main

import (
	"encoding/json"
	"regexp"
)

// Client -> server
//
//	{"type":"subscribe","topic":"room1"}
//	{"type":"unsubscribe","topic":"room1"}
//	{"type":"publish","topic":"room1","data":"hello"}
//	{"type":"who"}                      -> list of online users
type Inbound struct {
	Type  string          `json:"type"`
	Topic string          `json:"topic,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}

)

func parseCallSignal(raw json.RawMessage) (CallSignal, bool) {
	var signal CallSignal
	if len(raw) == 0 || len(raw) > 3500 || json.Unmarshal(raw, &signal) != nil {
		return signal, false
	}
	if !validCallID.MatchString(signal.CallID) {
		return signal, false
	}
	switch signal.Kind {
	case "offer", "answer", "ice":
		if len(signal.Payload) == 0 || !json.Valid(signal.Payload) || string(signal.Payload) == "null" {
			return signal, false
		}
	case "hangup":
		if len(signal.Payload) != 0 && string(signal.Payload) != "null" {
			return signal, false
		}
	default:
		return signal, false
	}
	return signal, true
}

// Server -> client
//
//	type: "message" | "presence" | "who" | "error" | "ok"
type Outbound struct {
	Type  string          `json:"type"`
	Topic string          `json:"topic,omitempty"`
	From  string          `json:"from,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
	TS    int64           `json:"ts,omitempty"`
}

func mustMarshal(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
