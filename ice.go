package main

import (
	"strings"
)

type iceServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

type iceServerResponse struct {
	ICEServers []iceServer `json:"iceServers"`
	TURNEnabled bool       `json:"turn_enabled"`
}

// configuredICEServers keeps the public STUN fallback and adds TURN only when
// all required credentials are present. TURN credentials are returned only
// by the authenticated API route.
func configuredICEServers(getenv func(string) string) iceServerResponse {
	servers := []iceServer{{URLs: []string{"stun:stun.l.google.com:19302"}}}
	urls := strings.FieldsFunc(getenv("TURN_URLS"), func(r rune) bool { return r == ',' || r == '\n' || r == '\r' })
	clean := make([]string, 0, len(urls))
	for _, raw := range urls {
		if u := strings.TrimSpace(raw); strings.HasPrefix(u, "turn:") || strings.HasPrefix(u, "turns:") {
			clean = append(clean, u)
		}
	}
	username, credential := strings.TrimSpace(getenv("TURN_USERNAME")), strings.TrimSpace(getenv("TURN_CREDENTIAL"))
	if len(clean) > 0 && username != "" && credential != "" {
		servers = append(servers, iceServer{URLs: clean, Username: username, Credential: credential})
		return iceServerResponse{ICEServers: servers, TURNEnabled: true}
	}
	return iceServerResponse{ICEServers: servers, TURNEnabled: false}
}
