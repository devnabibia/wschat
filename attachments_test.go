package main

import "testing"

func TestAllowedAttachmentType(t *testing.T) {
	for _, typ := range []string{"image/jpeg", "image/png", "image/gif", "image/webp", "application/pdf", "application/ogg", "audio/mpeg", "audio/ogg", "audio/webm", "video/mp4", "video/webm"} {
		if !allowedAttachmentType(typ) {
			t.Errorf("expected %q to be allowed", typ)
		}
	}
	for _, typ := range []string{"text/html", "application/x-msdownload", "image/svg+xml", "application/javascript", "text/plain"} {
		if allowedAttachmentType(typ) {
			t.Errorf("expected %q to be rejected", typ)
		}
	}
}

func TestCleanAttachmentName(t *testing.T) {
	cases := map[string]string{
		"../../secret.pdf": "secret.pdf",
		"": "attachment",
		".": "attachment",
		"folder\\photo.png": "photo.png",
	}
	for input, want := range cases {
		if got := cleanAttachmentName(input); got != want {
			t.Errorf("cleanAttachmentName(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestSHA256Hex(t *testing.T) {
	if got := sha256Hex([]byte("abc")); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("unexpected SHA-256 digest: %s", got)
	}
}
