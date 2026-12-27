package export

import "testing"

func TestNormalizeClocksFromBrowserTimestamps(t *testing.T) {
	in := Inputs{Meta: Meta{StartedAt: "2026-09-22T15:34:33.259Z", ClockOffsetMs: 10}}
	in.DOM = []DOMRecord{{TBrowser: 1790091273804}} // 545 ms after start + 10 offset
	end := int64(1790091275089)
	in.Net = []NetRecord{{TStart: 1790091275081, TEnd: &end}}
	normalizeClocks(&in)
	if in.DOM[0].T != 555 {
		t.Fatalf("dom t = %d", in.DOM[0].T)
	}
	if in.Net[0].TStart != 1832 || *in.Net[0].TEnd != 1840 || in.Net[0].T != 1832 {
		t.Fatalf("net %d %d %d", in.Net[0].TStart, *in.Net[0].TEnd, in.Net[0].T)
	}
	// already-relative records are untouched
	in2 := Inputs{Meta: in.Meta, DOM: []DOMRecord{{T: 42, TBrowser: 1790091273804}}}
	normalizeClocks(&in2)
	if in2.DOM[0].T != 42 {
		t.Fatal("relative t overwritten")
	}
}
