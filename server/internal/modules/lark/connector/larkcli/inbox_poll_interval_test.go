package larkcli

import (
	"testing"
	"time"

	adapter "github.com/nwverse/persona/server/internal/modules/lark/larkcli"
)

func TestSetPollIntervalClampsToFloorAndDefault(t *testing.T) {
	c := &Connector{}
	c.SetPollInterval(0)
	if c.inboxPoll != inboxPollDefault {
		t.Fatalf("zero interval = %v, want default %v", c.inboxPoll, inboxPollDefault)
	}
	c.SetPollInterval(-time.Second)
	if c.inboxPoll != inboxPollDefault {
		t.Fatalf("negative interval = %v, want default %v", c.inboxPoll, inboxPollDefault)
	}
	c.SetPollInterval(30 * time.Second)
	if c.inboxPoll != inboxPollMinimum {
		t.Fatalf("30s interval = %v, want floor %v", c.inboxPoll, inboxPollMinimum)
	}
	c.SetPollInterval(time.Minute)
	if c.inboxPoll != time.Minute {
		t.Fatalf("one minute interval = %v, want 1m", c.inboxPoll)
	}
	c.SetPollInterval(5 * time.Minute)
	if c.inboxPoll != 5*time.Minute {
		t.Fatalf("five minute interval = %v, want 5m", c.inboxPoll)
	}
}

func TestNewClampsConfiguredPollInterval(t *testing.T) {
	c := New(adapter.Config{InboxPoll: 30 * time.Second})
	if c.inboxPoll != inboxPollMinimum {
		t.Fatalf("constructor 30s poll = %v, want floor %v", c.inboxPoll, inboxPollMinimum)
	}
	c = New(adapter.Config{})
	if c.inboxPoll != inboxPollDefault {
		t.Fatalf("constructor unset poll = %v, want default %v", c.inboxPoll, inboxPollDefault)
	}
}
