package planusage

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestSaveLoad_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	want := Usage{
		FiveHour:  &Window{UsedPercentage: 42.5, ResetsAt: 1797590000},
		SevenDay:  &Window{UsedPercentage: 12, ResetsAt: 1798000000},
		UpdatedAt: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC),
	}
	if err := Save(dir, want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Load = %+v, want %+v", got, want)
	}
}

func TestLoad_NoFileIsEmpty(t *testing.T) {
	got, err := Load(t.TempDir())
	if err != nil || !reflect.DeepEqual(got, Usage{}) {
		t.Errorf("Load of an empty dir = %+v, %v; want zero Usage, nil", got, err)
	}
}

func TestLoad_CorruptFileErrors(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Error("Load of a corrupt file should fail")
	}
}

func TestSave_LeavesNoTempFiles(t *testing.T) {
	dir := t.TempDir()
	for i := range 3 {
		if err := Save(dir, Usage{FiveHour: &Window{UsedPercentage: float64(i)}}); err != nil {
			t.Fatalf("Save: %v", err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != FileName {
		t.Errorf("dir holds %v, want only %s", entries, FileName)
	}
}

func TestSave_MissingDirErrors(t *testing.T) {
	if err := Save(filepath.Join(t.TempDir(), "missing"), Usage{}); err == nil {
		t.Error("Save into a missing dir should fail")
	}
}

func TestMerge_KeepsTheNewestFigures(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	before := now.Add(-time.Hour)
	current := &Window{UsedPercentage: 40, ResetsAt: 2000}
	saved := Usage{FiveHour: current, SevenDay: &Window{UsedPercentage: 10, ResetsAt: 9000}, UpdatedAt: before}
	cases := []struct {
		name               string
		fiveHour, sevenDay *Window
		want               Usage
		changed            bool
	}{
		{"an idle session's earlier window loses", &Window{UsedPercentage: 90, ResetsAt: 1000}, nil, saved, false},
		{"the same figures change nothing", &Window{UsedPercentage: 40, ResetsAt: 2000}, &Window{UsedPercentage: 10, ResetsAt: 9000}, saved, false},
		{"a lower figure in the same window loses", &Window{UsedPercentage: 30, ResetsAt: 2000}, nil, saved, false},
		{"a higher figure in the same window wins", &Window{UsedPercentage: 55, ResetsAt: 2000}, nil,
			Usage{FiveHour: &Window{UsedPercentage: 55, ResetsAt: 2000}, SevenDay: saved.SevenDay, UpdatedAt: now}, true},
		{"a new window wins", &Window{UsedPercentage: 3, ResetsAt: 20000}, nil,
			Usage{FiveHour: &Window{UsedPercentage: 3, ResetsAt: 20000}, SevenDay: saved.SevenDay, UpdatedAt: now}, true},
		{"an absent window keeps the saved one", nil, &Window{UsedPercentage: 12, ResetsAt: 9000},
			Usage{FiveHour: current, SevenDay: &Window{UsedPercentage: 12, ResetsAt: 9000}, UpdatedAt: now}, true},
	}
	for _, c := range cases {
		got, changed := Merge(saved, c.fiveHour, c.sevenDay, now)
		if changed != c.changed || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: Merge = %+v, %v; want %+v, %v", c.name, got, changed, c.want, c.changed)
		}
	}
}

func TestMerge_IntoNothingSaved(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	got, changed := Merge(Usage{}, &Window{UsedPercentage: 5, ResetsAt: 100}, nil, now)
	want := Usage{FiveHour: &Window{UsedPercentage: 5, ResetsAt: 100}, UpdatedAt: now}
	if !changed || !reflect.DeepEqual(got, want) {
		t.Errorf("Merge into nothing = %+v, %v; want %+v, true", got, changed, want)
	}
}
