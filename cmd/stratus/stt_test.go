package main

import (
	"slices"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/config"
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

// The shared container starts only when the transcription or the speech endpoint points at
// it; after a start only the models of the endpoints that point at it are installed, so
// whisper is not downloaded when only speech is local.
func TestServe_StartsContainerOnlyForLocalEndpoint(t *testing.T) {
	const local, remote = "http://localhost:8011", "https://speech.example.com"
	for _, tc := range []struct {
		name, stt, tts string
		started        bool // what the starter reports
		wantStarts     int
		wantInstalls   []string
	}{
		{"both remote", remote, remote, true, 0, nil},
		{"transcription local", local, remote, true, 1, []string{"whisper-model"}},
		{"speech local", remote, local, true, 1, []string{"piper-model"}},
		{"both local", local, "http://127.0.0.1:8011", true, 1, []string{"whisper-model", "piper-model"}},
		{"start failed", local, local, false, 1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Default()
			cfg.STT.Endpoint, cfg.STT.Model = tc.stt, "whisper-model"
			cfg.Voice.TTSEndpoint, cfg.Voice.TTSModel = tc.tts, "piper-model"
			var starts []string
			var installs []string

			startLocalSTT(cfg,
				func(model string) bool { starts = append(starts, model); return tc.started },
				func(model string) { installs = append(installs, model) })

			if len(starts) != tc.wantStarts {
				t.Errorf("starter called %d times, want %d", len(starts), tc.wantStarts)
			}
			for _, m := range starts {
				if m != "whisper-model" {
					t.Errorf("starter got model %q, want the transcription model", m)
				}
			}
			if !slices.Equal(installs, tc.wantInstalls) {
				t.Errorf("installed %v, want %v", installs, tc.wantInstalls)
			}
		})
	}
}

// A transcription that finds the endpoint down starts the container again only when the
// transcription endpoint points at it, and then installs the model of each local endpoint.
func TestServe_RecoveryStartsOnlyForLocalTranscription(t *testing.T) {
	const local, remote = "http://localhost:8011", "https://speech.example.com"
	for _, tc := range []struct {
		name, stt, tts string
		started        bool // what the starter reports
		want           bool
		wantStarts     int
		wantInstalls   []string
	}{
		{"transcription remote, speech local", remote, local, true, false, 0, nil},
		{"transcription local", local, remote, true, true, 1, []string{"whisper-model"}},
		{"both local", local, local, true, true, 1, []string{"whisper-model", "piper-model"}},
		{"start failed", local, local, false, false, 1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Default()
			cfg.STT.Endpoint, cfg.STT.Model = tc.stt, "whisper-model"
			cfg.Voice.TTSEndpoint, cfg.Voice.TTSModel = tc.tts, "piper-model"
			starts := 0
			var installs []string

			got := recoverLocalSTT(cfg,
				func(string) bool { starts++; return tc.started },
				func(model string) { installs = append(installs, model) })

			if got != tc.want || starts != tc.wantStarts {
				t.Errorf("recover = %t with %d starts, want %t with %d", got, starts, tc.want, tc.wantStarts)
			}
			if !slices.Equal(installs, tc.wantInstalls) {
				t.Errorf("installed %v, want %v", installs, tc.wantInstalls)
			}
		})
	}
}
