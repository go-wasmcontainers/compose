package tree

import "testing"

func TestMeterUsed(t *testing.T) {
	var nilMeter *Meter
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("Used on a nil meter panicked: %v", r)
		}
	}()
	if nilMeter.Used() != 0 {
		t.Fatal("a nil meter has used nothing")
	}
	m := NewMeter(100)
	if err := m.Charge(Pos{}, 7); err != nil {
		t.Fatal(err)
	}
	if m.Used() != 7 {
		t.Fatalf("Used = %d, want 7", m.Used())
	}
}
