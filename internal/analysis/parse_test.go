package analysis

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestParseLines2026Layout(t *testing.T) {
	lines := []string{
		"Lap Lap Time T1 T2 T3 T4 Speed",
		"Raul FERNANDEZ APRILIA SPA",
		"1st 25 SuperFile Trackhouse MotoGP Team",
		"Runs=1 Total laps=3 Full laps=2 Valid laps=2",
		"Run # 1 Front Tyre Slick-Hard Rear Tyre Slick-Soft",
		"New Tyre New Tyre",
		"1 1'35.747 26.862 23.368 22.480 23.037 231.5",
		"2 1'29.824 * 21.096 23.025 22.490* 23.213 327.4",
		"3 1'40.010 P 21.096 23.025 22.490 33.399",
		"Marc MARQUEZ DUCATI SPA",
		"2nd 93",
		"Ducati Lenovo Team",
		"Runs=2 Total laps=2 Full laps=1 Valid laps=1",
		"Run # 2 Front Tyre Slick-Medium Rear Tyre Slick-Medium",
		"5 1'30.294 21.193 23.305 22.409 23.387 327.4",
		// A pit-entry lap under a minute has no minutes.
		"6 50.484 P 24.774 354.0",
	}
	laps := ParseLines(lines)
	if len(laps) != 5 {
		t.Fatalf("got %d laps, want 5: %+v", len(laps), laps)
	}
	l := laps[0]
	if l.RiderNumber != 25 || l.Lap != 1 || l.TimeMs != 95747 || *l.SectorMs[0] != 26862 || *l.TopSpeed != 231.5 || l.FrontTyre != "Slick-Hard" || l.RearTyre != "Slick-Soft" {
		t.Errorf("first lap wrong: %+v", l)
	}
	if !laps[1].Cancelled || laps[1].Pit {
		t.Errorf("lap 2 flags wrong: %+v", laps[1])
	}
	if !laps[2].Pit || laps[2].TopSpeed != nil {
		t.Errorf("lap 3 should be a pit lap without speed: %+v", laps[2])
	}
	if laps[3].RiderNumber != 93 || laps[3].Run != 2 || laps[3].FrontTyre != "Slick-Medium" {
		t.Errorf("second rider wrong: %+v", laps[3])
	}
	if laps[4].TimeMs != 50484 || !laps[4].Pit {
		t.Errorf("short pit lap wrong: %+v", laps[4])
	}
}

func TestParseLines2023AndMoto2Layouts(t *testing.T) {
	lines := []string{
		// 2023: one header line, and a stray nationality code from the other column.
		"1st 1 Francesco BAGNAIA DUCATI",
		"Ducati Lenovo Team",
		"Runs=1 Total laps=2 Full laps=1 Valid laps=1",
		"Run # 1 Front Tyre Slick-Hard Rear TyreSlick-Medium",
		"1 1'52.389 30.053 22.888 35.176 24.272 267.9",
		"ITA 2 1'46.903 25.025 22.555 35.044 24.279 346.1",
		// Moto2: the number shares the Runs= line, and there are no run headers.
		"Senna AGIUS LIQUI MOLY Dynavolt AUS",
		"1st 81 Runs=2 Total laps=3 Full laps=2 Valid laps=2",
		"1 1'37.950 27.479 23.637 22.831 24.003 194.2",
		"2 1'40.000 P 22.148 23.509 22.756 31.587",
		"3 4'10.000 22.148 23.509 22.756 23.966 275.0",
	}
	laps := ParseLines(lines)
	if len(laps) != 5 {
		t.Fatalf("got %d laps, want 5: %+v", len(laps), laps)
	}
	if laps[1].RiderNumber != 1 || laps[1].Lap != 2 || laps[1].RearTyre != "Slick-Medium" {
		t.Errorf("2023 lap wrong: %+v", laps[1])
	}
	if laps[2].RiderNumber != 81 || laps[2].Run != 1 || laps[4].Run != 2 {
		t.Errorf("Moto2 runs wrong: %+v %+v", laps[2], laps[4])
	}
}

// TestRealPDFs checks every downloaded session in MOTOGP_TEST_DATA (a data
// directory from the app, containing raw/<year>/<code>/<class>/<session>/)
// against the official lap counts. It is skipped when the variable is unset.
func TestRealPDFs(t *testing.T) {
	dir := os.Getenv("MOTOGP_TEST_DATA")
	if dir == "" {
		t.Skip("set MOTOGP_TEST_DATA to a data directory to check real PDFs")
	}
	pdfs, _ := filepath.Glob(filepath.Join(dir, "raw", "*", "*", "*", "*", "analysis.pdf"))
	if len(pdfs) == 0 {
		t.Fatalf("no analysis.pdf files under %s/raw", dir)
	}
	total := 0
	for _, p := range pdfs {
		laps, err := ParseFile(p)
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		total += len(laps)
		var cls struct {
			Classification []struct {
				Rider struct {
					Number   int    `json:"number"`
					FullName string `json:"full_name"`
				} `json:"rider"`
				TotalLaps *int `json:"total_laps"`
			} `json:"classification"`
		}
		b, err := os.ReadFile(filepath.Join(filepath.Dir(p), "classification.json"))
		if err != nil || json.Unmarshal(b, &cls) != nil {
			t.Errorf("%s: unreadable classification", p)
			continue
		}
		counts := map[int]int{}
		for _, l := range laps {
			counts[l.RiderNumber]++
		}
		for _, r := range cls.Classification {
			if r.TotalLaps != nil && *r.TotalLaps > 0 && counts[r.Rider.Number] != *r.TotalLaps {
				t.Errorf("%s: %s official %d laps, parsed %d", p, r.Rider.FullName, *r.TotalLaps, counts[r.Rider.Number])
			}
		}
	}
	t.Logf("%d sessions, %d laps", len(pdfs), total)
}
