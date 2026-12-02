package main

import "testing"

func TestCredentialsForPortal(t *testing.T) {
	got, err := credentialsForPortal("test@yd", "p<&密🔐", "192.0.2.10", "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	want := portalCredentials{
		password: "9b3a72a90716debd185a9390f9fd2af8",
		info:     "{SRBX1}jjHc9IsTf7Q+XK1h7KCBJAvlvMP2yZoQDQcqqxcN3GkDSWAliT1VYDuTSxEzCT5ua9fA1tnhX9mVCqxVvUzofjOG/f1aFQwRgf2qGEiecmqkz24G1wknjIEiUzQ9asD5",
		checksum: "9800a8c58edbb3eadb0413004501f78e793e724d",
	}
	if got != want {
		t.Fatalf("认证参数为 %+v，预期为 %+v", got, want)
	}
}
