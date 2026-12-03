package main

import (
	"strings"
	"testing"
)

func TestValidUser(t *testing.T) {
	tests := []struct {
		name string
		ok   bool
	}{
		{"dennis_01", true},
		{"ab", true},
		{strings.Repeat("a", 33), false},
		{"has space", false},
		{"x", false},
		{"user-name", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := validUser.MatchString(tt.name); got != tt.ok {
			t.Errorf("validUser(%q) = %v, want %v", tt.name, got, tt.ok)
		}
	}
}

func TestValidTopic(t *testing.T) {
	for _, topic := range []string{"general", "team.chat", "room-1", "events:live", "a"} {
		if !validTopic.MatchString(topic) {
			t.Errorf("expected topic %q to be valid", topic)
		}
	}
	for _, topic := range []string{"", "has space", "../admin", " leading", "x/y"} {
		if validTopic.MatchString(topic) {
			t.Errorf("expected topic %q to be invalid", topic)
		}
	}
}
