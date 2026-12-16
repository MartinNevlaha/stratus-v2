package main

import (
	"slices"
	"testing"
)

func TestSTTRunArgs_GPU(t *testing.T) {
	args := sttRunArgs("Systran/faster-whisper-large-v3", true)

	if !slices.Contains(args, sttImageCUDA) {
		t.Errorf("args %v missing CUDA image", args)
	}
	i := slices.Index(args, "--gpus")
	if i < 0 || i+1 >= len(args) || args[i+1] != "all" {
		t.Errorf("args %v missing --gpus all", args)
	}
	if !slices.Contains(args, "WHISPER__MODEL=Systran/faster-whisper-large-v3") {
		t.Errorf("args %v missing model env", args)
	}
	if args[len(args)-1] != sttImageCUDA {
		t.Errorf("image must be the last argument, got %q", args[len(args)-1])
	}
}

func TestSTTRunArgs_CPU(t *testing.T) {
	args := sttRunArgs("m", false)

	if args[len(args)-1] != sttImageCPU {
		t.Errorf("image = %q, want %q", args[len(args)-1], sttImageCPU)
	}
	if slices.Contains(args, "--gpus") {
		t.Errorf("args %v must not request GPU", args)
	}
}

// speaches runs as user ubuntu and caches models in its home directory. A volume
// mounted elsewhere is invisible to it, so models were lost on every container recreate.
func TestSTTRunArgs_CacheVolumeMatchesSpeachesUser(t *testing.T) {
	args := sttRunArgs("m", false)

	want := "stratus-whisper-cache:/home/ubuntu/.cache/huggingface"
	i := slices.Index(args, "-v")
	if i < 0 || i+1 >= len(args) || args[i+1] != want {
		t.Errorf("args %v: volume = want %q", args, want)
	}
}

// The container is shared by every `stratus serve` on the machine, so it must
// outlive any single one of them and come back after a Docker or host restart.
func TestSTTRunArgs_RestartsUnlessStopped(t *testing.T) {
	args := sttRunArgs("m", true)

	i := slices.Index(args, "--restart")
	if i < 0 || i+1 >= len(args) || args[i+1] != "unless-stopped" {
		t.Errorf("args %v missing --restart unless-stopped", args)
	}
	if i >= slices.Index(args, sttImageCUDA) {
		t.Errorf("args %v: --restart must come before the image", args)
	}
}
