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
