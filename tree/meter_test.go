package tree

import "testing"

func TestMeter(t *testing.T) {
	var nilMeter *Meter
	if err := nilMeter.Charge(Pos{}, 1<<40); err != nil {
		t.Fatalf("a nil meter is unbounded: %v", err)
	}
	m := NewMeter(10)
	if err := m.Charge(Pos{}, 10); err != nil {
		t.Fatalf("exactly the bound: %v", err)
	}
	if m.Used() != 10 {
		t.Fatalf("used %d", m.Used())
	}
	if err := m.Charge(Pos{}, 1); err == nil {
		t.Fatal("one over the bound accepted")
	}
	if err := m.Charge(Pos{}, 0); err != nil {
		t.Fatalf("a zero charge is free: %v", err)
	}
	m = NewMeter(10)
	if err := m.Charge(Pos{}, int(^uint(0)>>1)); err == nil {
		t.Fatal("a charge of MaxInt accepted")
	}
	if err := m.Charge(Pos{}, 1); err == nil {
		t.Fatal("a refused meter forgot it was refused")
	}
}

func TestSize(t *testing.T) {
	root := NewMap(Pos{})
	root.Set("kk", NewString("vvv", Pos{}))
	if got, want := Size(root), 2*NodeCost+len("kk")+len("vvv"); got != want {
		t.Fatalf("Size = %d, want %d", got, want)
	}
}
