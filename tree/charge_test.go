package tree

import "testing"

func TestMeter(t *testing.T) {
	var nilMeter *Meter
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("a nil meter must be free, it was not")
			}
		}()
		if err := nilMeter.Charge(Pos{}, 1<<30); err != nil {
			t.Errorf("a nil meter is unbounded: %v", err)
		}
	}()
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
	// A refusal bills nothing: the caller that ignores it is not helped by
	// a meter that stays refused, and a smaller charge still fits.
	if err := m.Charge(Pos{}, 11); err == nil || m.Used() != 0 {
		t.Fatalf("refused charge billed: used %d, err %v", m.Used(), err)
	}
	if err := m.Charge(Pos{}, 1); err != nil {
		t.Fatalf("a smaller charge after a refusal: %v", err)
	}
}

// Each charge of a reader is held on its own: the node charge by a document
// whose bytes are few, the byte charge by one whose nodes are few.
func TestReadersChargeTheMeter(t *testing.T) {
	nodes := Limits{Meter: NewMeter(NodeCost)}
	if _, err := ParseYAML("n.yaml", []byte("k: v\n"), nodes); err == nil {
		t.Error("2 nodes in a budget of 1 accepted")
	}
	bytesOnly := Limits{Meter: NewMeter(2*NodeCost + 50)}
	if _, err := ParseYAML("b.yaml", []byte("k: vvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvv\n"), bytesOnly); err == nil {
		t.Error("62 bytes in a budget of 50 accepted")
	}
	ok := Limits{Meter: NewMeter(2*NodeCost + 50)}
	if _, err := ParseYAML("o.yaml", []byte("k: vvvvvvvvvvvv\n"), ok); err != nil {
		t.Errorf("a document inside the budget: %v", err)
	}
}

func TestSize(t *testing.T) {
	root := NewMap(Pos{})
	root.Set("kk", NewString("vvv", Pos{}))
	if got, want := Size(root), 2*NodeCost+len("kk")+len("vvv"); got != want {
		t.Fatalf("Size = %d, want %d", got, want)
	}
}
