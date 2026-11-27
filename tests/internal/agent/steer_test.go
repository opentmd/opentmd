package agent

import "testing"

func TestSteerRequiresActiveTurn(t *testing.T) {
	a := &Agent{}
	if a.Steer("too early") {
		t.Fatal("Steer should fail before a turn starts")
	}

	a.beginSteer()
	defer a.endSteer()
	if !a.Steer("  folded in  ") {
		t.Fatal("Steer should accept a message during a turn")
	}
	if a.Steer("   ") {
		t.Fatal("blank messages should be rejected")
	}

	got := a.takeSteer()
	if len(got) != 1 || got[0] != "folded in" {
		t.Fatalf("takeSteer = %v", got)
	}
	if again := a.takeSteer(); len(again) != 0 {
		t.Fatalf("takeSteer should drain the queue, got %v", again)
	}
}

func TestSteerQueueCapacity(t *testing.T) {
	a := &Agent{}
	a.beginSteer()
	defer a.endSteer()
	for i := 0; i < steerQueueSize; i++ {
		if !a.Steer("msg") {
			t.Fatalf("message %d should fit", i)
		}
	}
	if a.Steer("overflow") {
		t.Fatal("queue should report full instead of blocking")
	}
}
