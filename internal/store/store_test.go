package store

import (
	"context"
	"testing"

	"github.com/lancewilhelm/motogp-timing/internal/analysis"
)

func TestSaveAndReadEvent(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.UpsertEvent(ctx, Event{ID: "e1", Year: 2026, Code: "VAL", Name: "GRAND PRIX OF VALENCIA", DateStart: "2026-11-27"}); err != nil {
		t.Fatal(err)
	}
	pos, laps := 1, 2
	t1, speed := 21000, 351.7
	err = s.SaveSession(ctx,
		Session{ID: "s1", EventID: "e1", Class: "MotoGP", Key: "RAC", Type: "RAC", Date: "2026-11-29T14:00:00Z", Status: "FINISHED", HasAnalysis: true},
		[]Result{{RiderNumber: 25, RiderName: "Raul Fernandez", Position: &pos, TotalLaps: &laps, Time: "3:00.000"}},
		[]analysis.Lap{
			{RiderNumber: 25, Lap: 1, TimeMs: 95000, Run: 1, SectorMs: [4]*int{&t1}},
			{RiderNumber: 25, Lap: 2, TimeMs: 89000, Run: 1, TopSpeed: &speed, Cancelled: true, FrontTyre: "Slick-Hard", RearTyre: "Slick-Soft"},
		})
	if err != nil {
		t.Fatal(err)
	}
	lib, err := s.Library(ctx)
	if err != nil || len(lib) != 1 || lib[0].Laps != 2 || lib[0].Name != "Grand Prix of Valencia" {
		t.Fatalf("library = %+v, %v", lib, err)
	}
	d, err := s.EventData(ctx, 2026, "VAL", "MotoGP")
	if err != nil {
		t.Fatal(err)
	}
	sd := d.Sessions["RAC"]
	if sd == nil || sd.Label != "Race" || len(sd.Riders) != 1 || d.Classes[0] != "MotoGP" {
		t.Fatalf("event data = %+v", d)
	}
	want := `[[25,1,95000,21000,null,null,null,null,0,0,1,"",""],[25,2,89000,null,null,null,null,351.7,1,0,1,"Slick-Hard","Slick-Soft"]]`
	if string(sd.Laps) != want {
		t.Fatalf("laps = %s, want %s", sd.Laps, want)
	}
	st, err := s.SessionState(ctx, "s1")
	if err != nil || !st.Synced || !st.HasAnalysis || st.ParserVersion != ParserVersion {
		t.Fatalf("state = %+v, %v", st, err)
	}
	if _, err := s.EventData(ctx, 2026, "VAL", "Moto3"); err != ErrNotFound {
		t.Fatalf("missing class should be ErrNotFound, got %v", err)
	}
}

func TestTitleCase(t *testing.T) {
	for in, want := range map[string]string{
		"GRAND PRIX OF VALENCIA":                 "Grand Prix of Valencia",
		"GRAN PREMIO D'ITALIA":                   "Gran Premio d'Italia",
		"GRAN PREMIO DE LA COMUNITAT VALENCIANA": "Gran Premio de la Comunitat Valenciana",
	} {
		if got := TitleCase(in); got != want {
			t.Errorf("TitleCase(%q) = %q, want %q", in, got, want)
		}
	}
}
