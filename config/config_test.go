package config

import (
	"strings"
	"testing"
)

func TestConfiguration(t *testing.T) {
	c := config{ApiID: 1, ApiHash: "dummy", BotToken: "dummy", LogChannelID: -100123, Host: "https://bot.invalid", GatewaySecret: strings.Repeat("a", 64)}
	if c.valid() || c.Allows(1) {
		t.Fatal("no allowlist")
	}
	for _, s := range []string{"", "1,", "0", "1,-2", "a", "1, ,2", "9007199254740992"} {
		if c.AllowedUsers.Decode(s) == nil {
			t.Fatal("bad allowlist")
		}
	}
	if c.AllowedUsers.Decode("1, 2") != nil || !c.valid() || !c.Allows(2) || c.Allows(3) {
		t.Fatal("valid allowlist")
	}
	c.Host = "http://bot.invalid"
	if c.valid() {
		t.Fatal("plain HTTP")
	}
	c.Host = "https://bot.invalid"
	c.GatewaySecret = ""
	if c.valid() {
		t.Fatal("empty secret")
	}
}
