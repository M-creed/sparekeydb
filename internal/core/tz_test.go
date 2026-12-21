package core

import (
	"context"
	"testing"
	"time"
)

// A dump records when it was made as the dump host's wall clock, with no zone.
// pg_restore prints that value back with the name of the zone on whichever
// machine reads it, so the printed zone says nothing about the dump. Reading it
// as the dump's own zone made the same dump look two hours older on a UTC
// machine than on a Cairo one: the report showed "03:48:25 UTC" for a dump
// taken at 01:48:25Z, and the completeness check then called a manifest
// captured one second earlier stale.
//
// The dump below was taken at 01:48:25Z on a machine at UTC+2, one second after
// the manifest. Each case passes the string that pg_restore prints for it on a
// machine in that zone.
func TestArchiveTimeIsZoneIndependent(t *testing.T) {
	cairo, err := time.LoadLocation("Africa/Cairo")
	if err != nil {
		t.Fatalf("load Africa/Cairo: %v", err)
	}
	defer func(saved *time.Location) { time.Local = saved }(time.Local)

	const captured = "2026-12-21T01:48:24Z"
	const wantLabel = "2026-12-21 03:48:25" + DumpDateNote

	zones := []struct {
		name    string
		loc     *time.Location
		archive string // what pg_restore prints on a machine in that zone
	}{
		{"UTC", time.UTC, "2026-12-21 03:48:25 UTC"},
		{"Africa/Cairo", cairo, "2026-12-21 03:48:25 EET"},
	}

	var firstLabel, firstStatus string
	for i, zone := range zones {
		time.Local = zone.loc

		label := DumpDateLabel(zone.archive)
		if label != wantLabel {
			t.Errorf("%s: dump date label = %q, want %q", zone.name, label, wantLabel)
		}

		c := &Checker{
			Dump: &DumpInfo{Date: zone.archive},
			Manifest: &Manifest{
				CapturedAt: captured,
				Tables:     []string{"public.t"},
				RowsTotal:  1,
			},
		}
		ch, reasons := c.checkCompleteness(context.Background())
		if ch.Status != StatusPass {
			t.Errorf("%s: completeness = %s, want pass (reasons %v)", zone.name, ch.Status, reasons)
		}
		for _, r := range reasons {
			if r.Code == "manifest.stale" || r.Code == "manifest.after_dump" {
				t.Errorf("%s: %s fired on a dump taken one second after the manifest: %s",
					zone.name, r.Code, r.Detail)
			}
		}

		// The same dump must read the same way in every zone.
		if i == 0 {
			firstLabel, firstStatus = label, ch.Status
			continue
		}
		if label != firstLabel {
			t.Errorf("%s: label %q differs from %q in %s", zone.name, label, firstLabel, zones[0].name)
		}
		if ch.Status != firstStatus {
			t.Errorf("%s: status %q differs from %q in %s", zone.name, ch.Status, firstStatus, zones[0].name)
		}
	}
}

// The range covers the zone, it does not swallow the check: a manifest that
// really is far from the dump is still called out, in both directions.
func TestManifestOrderingStillFires(t *testing.T) {
	cases := []struct {
		name     string
		captured string
		code     string
	}{
		{"manifest two days older", "2026-12-19T01:48:24Z", "manifest.stale"},
		{"manifest a day newer", "2026-12-22T01:48:24Z", "manifest.after_dump"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &Checker{
				Dump: &DumpInfo{Date: "2026-12-21 03:48:25 UTC"},
				Manifest: &Manifest{
					CapturedAt: tc.captured,
					Tables:     []string{"public.t"},
					RowsTotal:  1,
				},
			}
			ch, reasons := c.checkCompleteness(context.Background())
			if ch.Status != StatusWarn {
				t.Fatalf("completeness = %s, want warn", ch.Status)
			}
			for _, r := range reasons {
				if r.Code == tc.code {
					return
				}
			}
			t.Fatalf("want reason %s, got %v", tc.code, reasons)
		})
	}
}

func TestParseArchiveWallClock(t *testing.T) {
	cases := []struct {
		in   string
		want string // "" means it must not parse
	}{
		{"2026-12-21 03:48:25 UTC", "2026-12-21 03:48:25"},
		{"2026-12-21 03:48:25 EET", "2026-12-21 03:48:25"},
		{"2026-12-21 03:48:25 +02", "2026-12-21 03:48:25"},
		{"2026-12-21 03:48:25.123456 -0500", "2026-12-21 03:48:25"},
		{"2026-12-21 03:48:25", "2026-12-21 03:48:25"},
		{"", ""},
		{"not a date", ""},
	}
	for _, tc := range cases {
		got, ok := parseArchiveWallClock(tc.in)
		if tc.want == "" {
			if ok {
				t.Errorf("%q parsed to %s, want no parse", tc.in, got)
			}
			continue
		}
		if !ok {
			t.Errorf("%q did not parse", tc.in)
			continue
		}
		if s := got.Format("2006-01-02 15:04:05"); s != tc.want {
			t.Errorf("%q -> %s, want %s", tc.in, s, tc.want)
		}
	}
}
