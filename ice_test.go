package main

import "testing"

func TestConfiguredICEServers(t *testing.T) {
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	got := configuredICEServers(get)
	if got.TURNEnabled || len(got.ICEServers) != 1 || got.ICEServers[0].URLs[0] != "stun:stun.l.google.com:19302" {
		t.Fatalf("unexpected STUN-only config: %#v", got)
	}

	env["TURN_URLS"] = "turn:relay.example.com:3478, turns:relay.example.com:5349"
	env["TURN_USERNAME"] = "user"
	env["TURN_CREDENTIAL"] = "secret"
	got = configuredICEServers(get)
	if !got.TURNEnabled || len(got.ICEServers) != 2 {
		t.Fatalf("TURN config not enabled: %#v", got)
	}
	if got.ICEServers[1].Username != "user" || got.ICEServers[1].Credential != "secret" || len(got.ICEServers[1].URLs) != 2 {
		t.Fatalf("unexpected TURN server config: %#v", got.ICEServers[1])
	}

	env["TURN_CREDENTIAL"] = ""
	got = configuredICEServers(get)
	if got.TURNEnabled || len(got.ICEServers) != 1 {
		t.Fatalf("incomplete credentials must not enable TURN: %#v", got)
	}

	env["TURN_CREDENTIAL"] = "secret"
	env["TURN_URLS"] = "https://not-a-turn-server.example"
	got = configuredICEServers(get)
	if got.TURNEnabled || len(got.ICEServers) != 1 {
		t.Fatalf("non-TURN URL must be ignored: %#v", got)
	}
}
