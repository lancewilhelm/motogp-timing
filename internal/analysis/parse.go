package analysis

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Lap is one timed lap from the Analysis PDF. Sector times and top speed are
// nil when the PDF leaves them blank (for example on a lap that ends in the pits).
type Lap struct {
	RiderNumber int      `json:"rider_number"`
	RiderName   string   `json:"rider_name"`
	Run         int      `json:"run"`
	FrontTyre   string   `json:"front_tyre,omitempty"`
	RearTyre    string   `json:"rear_tyre,omitempty"`
	Lap         int      `json:"lap"`
	TimeMs      int      `json:"lap_time_ms"`
	SectorMs    [4]*int  `json:"sectors_ms"`
	TopSpeed    *float64 `json:"top_speed"`
	Cancelled   bool     `json:"cancelled"`
	Pit         bool     `json:"pit"`
}

var (
	// Rider number line above each "Runs=" line: "1st 25" (2026),
	// "1st 1 Francesco BAGNAIA DUCATI" (2023), or just "25" when unclassified.
	numRE = regexp.MustCompile(`^(?:\d+(?:st|nd|rd|th)\s+)?(\d{1,3})(?:\s+(.+))?$`)
	// 2023 sometimes drops the spaces: "Front Tyre Slick-MediumRear TyreSlick-Medium".
	runRE  = regexp.MustCompile(`(\d+)\s*Front Tyre\s*(\S+?)\s*Rear Tyre\s*(\S+)`)
	lapRE  = regexp.MustCompile(`^(\d{1,3})\s+(\d+'\d\d\.\d{3}|\d{1,2}\.\d{3})((?:\s*[*P])*)(?:\s+(.*))?$`)
	numsRE = regexp.MustCompile(`\d+\.\d+`)
	// The neighbouring column's nationality code can land at the start of a row.
	natRE = regexp.MustCompile(`^[A-Z]{3} (\d)`)
)

func toMs(t string) int {
	min := 0
	if m, s, ok := strings.Cut(t, "'"); ok {
		min, _ = strconv.Atoi(m)
		t = s
	}
	sec, _ := strconv.ParseFloat(t, 64)
	return min*60000 + int(sec*1000+0.5)
}

func findRider(recent []string) (int, string, bool) {
	for i := len(recent) - 1; i >= 0; i-- {
		line := recent[i]
		if lapRE.MatchString(line) {
			break
		}
		if m := numRE.FindStringSubmatch(line); m != nil {
			n, _ := strconv.Atoi(m[1])
			name := m[2]
			if name == "" && i > 0 {
				name = recent[i-1]
			}
			return n, name, true
		}
	}
	return 0, "", false
}

// ParseLines turns Analysis PDF text lines (see Lines) into laps.
func ParseLines(lines []string) []Lap {
	var (
		laps        []Lap
		haveRider   bool
		num, run    int
		name        string
		front, rear string
		runHeaders  bool
		recent      []string
	)
	for _, raw := range lines {
		line := natRE.ReplaceAllString(strings.TrimSpace(raw), "$1")
		switch {
		case strings.Contains(line, "Runs="):
			// Moto2 and Moto3 put the number on the same line: "1st 81 Runs=1 Total laps=22 ...".
			before, _, _ := strings.Cut(line, "Runs=")
			from := max(0, len(recent)-4)
			ctx := recent[from:]
			if before = strings.TrimSpace(before); before != "" {
				ctx = append(slices.Clone(ctx), before)
			}
			num, name, haveRider = findRider(ctx)
			// Classes without tyre data have no "Run #" headers; runs then start after each pit stop.
			run, front, rear, runHeaders = 1, "", "", false
		case runRE.MatchString(line):
			m := runRE.FindStringSubmatch(line)
			run, _ = strconv.Atoi(m[1])
			front, rear = m[2], m[3]
			runHeaders = true
		case haveRider && lapRE.MatchString(line):
			m := lapRE.FindStringSubmatch(line)
			flags := m[3]
			// A pit-entry lap under a minute prints without minutes ("3 50.484 P ...");
			// only trust that short form when the P is there.
			if !strings.Contains(m[2], "'") && !strings.Contains(flags, "P") {
				break
			}
			lapNo, _ := strconv.Atoi(m[1])
			l := Lap{
				RiderNumber: num, RiderName: name, Run: run, FrontTyre: front, RearTyre: rear,
				Lap: lapNo, TimeMs: toMs(m[2]),
				Cancelled: strings.Contains(flags, "*"), Pit: strings.Contains(flags, "P"),
			}
			nums := numsRE.FindAllString(m[4], -1)
			for i := 0; i < 4 && i < len(nums); i++ {
				v := toMs(nums[i])
				l.SectorMs[i] = &v
			}
			if len(nums) > 4 {
				if v, err := strconv.ParseFloat(nums[4], 64); err == nil {
					l.TopSpeed = &v
				}
			}
			laps = append(laps, l)
			if l.Pit && !runHeaders {
				run++
			}
		}
		recent = append(recent, line)
		if len(recent) > 8 {
			recent = recent[len(recent)-8:]
		}
	}
	return laps
}

// ParseFile reads and parses an Analysis PDF.
func ParseFile(path string) ([]Lap, error) {
	lines, err := Lines(path)
	if err != nil {
		return nil, err
	}
	return ParseLines(lines), nil
}
