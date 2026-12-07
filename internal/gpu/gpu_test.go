package gpu

import "testing"

func TestParseNvidiaSMI(t *testing.T) {
	sample := "NVIDIA GeForce RTX 4070, 68, 1950, 4198, 12282, 61, 138.45\n"
	st, ok := ParseNvidiaSMI(sample)
	if !ok {
		t.Fatal("expected valid parse")
	}
	if !st.Available || st.Vendor != "NVIDIA" || st.Name != "RTX 4070" {
		t.Fatalf("unexpected identity: %+v", st)
	}
	if !st.HasUtil || st.UtilPct != 68 || st.FreqMHz != 1950 || !st.HasTemp || st.TempC != 61 || !st.HasPower {
		t.Fatalf("unexpected metrics: %+v", st)
	}
	if !st.HasVRAM || st.VRAMUsed == 0 || st.VRAMTotal <= st.VRAMUsed {
		t.Fatalf("unexpected VRAM: %+v", st)
	}
}

func TestParseNvidiaSMINotAvailableFields(t *testing.T) {
	sample := "NVIDIA GTX 1060, 42, 1600, 1024, 6144, 55, [N/A]\n"
	st, ok := ParseNvidiaSMI(sample)
	if !ok {
		t.Fatal("expected valid parse even with N/A power")
	}
	if st.HasPower {
		t.Fatalf("expected HasPower=false for [N/A]")
	}
}
