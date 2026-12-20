package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Sentinel errors for config validation.
var (
	// ErrInvalidWikiConfig is returned when a WikiConfig field violates its bounds.
	// 0 is the unlimited sentinel for page/token count fields; negative values are rejected.
	ErrInvalidWikiConfig = errors.New("wiki: invalid config")
)

// ValidateWikiConfig checks WikiConfig bounds. It enforces:
//   - MaxPagesPerIngest >= 0  (0 = unlimited sentinel)
//   - OnboardingMaxPages >= 0 (0 = unlimited sentinel)
//   - IngestTokenBudget >= 0  (0 = unlimited sentinel)
//
// All other fields are not validated here; use the API-layer validateWikiConfig
// for VaultPath resolution and enum checks.
func ValidateWikiConfig(cfg *WikiConfig) error {
	if cfg.MaxPagesPerIngest < 0 {
		return fmt.Errorf("%w: MaxPagesPerIngest=%d must be >= 0 (0 = unlimited)", ErrInvalidWikiConfig, cfg.MaxPagesPerIngest)
	}
	if cfg.OnboardingMaxPages < 0 {
		return fmt.Errorf("%w: OnboardingMaxPages=%d must be >= 0 (0 = unlimited)", ErrInvalidWikiConfig, cfg.OnboardingMaxPages)
	}
	if cfg.IngestTokenBudget < 0 {
		return fmt.Errorf("%w: IngestTokenBudget=%d must be >= 0 (0 = unlimited)", ErrInvalidWikiConfig, cfg.IngestTokenBudget)
	}
	if cfg.ClusterIntervalMinutes != 0 && cfg.ClusterIntervalMinutes < 5 {
		return fmt.Errorf("%w: ClusterIntervalMinutes=%d must be 0 or >= 5", ErrInvalidWikiConfig, cfg.ClusterIntervalMinutes)
	}
	if cfg.ClusterMinSources < 0 || (cfg.ClusterMinSources > 0 && cfg.ClusterMinSources < 2) {
		return fmt.Errorf("%w: ClusterMinSources=%d must be 0 or >= 2", ErrInvalidWikiConfig, cfg.ClusterMinSources)
	}
	if cfg.VaultPullIntervalMinutes < 0 {
		return fmt.Errorf("%w: VaultPullIntervalMinutes=%d must be >= 0", ErrInvalidWikiConfig, cfg.VaultPullIntervalMinutes)
	}
	if cfg.IngestHTTPTimeoutSec < 0 {
		return fmt.Errorf("%w: IngestHTTPTimeoutSec=%d must be >= 0", ErrInvalidWikiConfig, cfg.IngestHTTPTimeoutSec)
	}
	return nil
}

type SyncState struct {
	SyncedVersion string            `json:"synced_version"`
	AssetHashes   map[string]string `json:"asset_hashes,omitempty"`
	SkippedFiles  []string          `json:"skipped_files,omitempty"`
}

type LLMConfig struct {
	Provider             string  `json:"provider"`
	Model                string  `json:"model"`
	APIKey               string  `json:"api_key,omitempty"`
	BaseURL              string  `json:"base_url,omitempty"`
	Timeout              int     `json:"timeout,omitempty"`
	MaxTokens            int     `json:"max_tokens,omitempty"`
	Temperature          float64 `json:"temperature,omitempty"`
	MaxRetries           int     `json:"max_retries,omitempty"`
	Effort               string  `json:"effort,omitempty"`
	Concurrency          int     `json:"concurrency,omitempty"`
	MinRequestIntervalMs int     `json:"min_request_interval_ms,omitempty"`
	// ContextTokens is the model's context window in tokens; 0 means unknown.
	// The wiki and onboarding input limits grow with it above 32768.
	ContextTokens int `json:"context_tokens,omitempty"`
}

// LearnConfig configures the workflow `learn → complete` pipeline.
type LearnConfig struct {
	// PipelineTimeoutSec caps the runtime of the wiki autodoc step. Default
	// 180 — increase if using a slow local LLM enricher (Ollama, large context).
	PipelineTimeoutSec int `json:"pipeline_timeout_sec"`
}

// WikiConfig configures the Wiki ingestion and Vault sync subsystem.
type WikiConfig struct {
	Enabled       bool `json:"enabled"`
	IngestOnEvent bool `json:"ingest_on_event"`
	// MaxPagesPerIngest caps the number of pages processed per ingest run.
	// 0 is the unlimited sentinel — all pages will be processed.
	// Negative values are invalid and will be rejected by ValidateWikiConfig.
	MaxPagesPerIngest  int     `json:"max_pages_per_ingest"`
	StalenessThreshold float64 `json:"staleness_threshold"`
	MaxPageSizeTokens  int     `json:"max_page_size_tokens"`
	VaultPath          string  `json:"vault_path"`
	VaultSyncOnSave    bool    `json:"vault_sync_on_save"`
	OnboardingDepth    string  `json:"onboarding_depth"`
	// OnboardingMaxPages caps the number of wiki pages generated during onboarding.
	// 0 is the unlimited sentinel — all pages computed by auto_depth will be generated.
	// Negative values are invalid and will be rejected by ValidateWikiConfig.
	OnboardingMaxPages int `json:"onboarding_max_pages"`
	// IngestTokenBudget is the cumulative LLM token budget for a single full-ingest run.
	// 0 is the unlimited sentinel — no budget guard is applied.
	// Negative values are invalid and will be rejected by ValidateWikiConfig.
	//
	// Note: the orchestrator checks the budget AFTER each page is persisted,
	// so one over-budget page is always written before aborting. This is
	// intentional — it preserves partial-success semantics and avoids
	// mid-page rollback.
	IngestTokenBudget int `json:"ingest_token_budget"`

	// --- Karpathy-style ingest & second-brain settings ---

	// InboxWatcherEnabled turns on the fsnotify watcher that auto-ingests
	// files dropped into <VaultPath>/<InboxDir>. Requires VaultPath != "".
	InboxWatcherEnabled bool `json:"inbox_watcher_enabled"`

	// InboxDir is the subdirectory of the vault watched for new raw sources.
	// Default: "00-Inbox".
	InboxDir string `json:"inbox_dir"`

	// LinkSuggesterEnabled runs a second LLM pass after page generation that
	// proposes stub wiki pages for concepts mentioned but not yet present.
	LinkSuggesterEnabled bool `json:"link_suggester_enabled"`

	// ClusterSynthesisEnabled turns on the periodic job that groups raw
	// pages by tag and synthesizes a single "topic" page per cluster.
	ClusterSynthesisEnabled bool `json:"cluster_synthesis_enabled"`

	// ClusterIntervalMinutes is how often the cluster job runs. Min 5.
	ClusterIntervalMinutes int `json:"cluster_interval_minutes"`

	// ClusterMinSources is the minimum number of raw pages per cluster
	// bucket required before a topic page is synthesized. Min 2.
	ClusterMinSources int `json:"cluster_min_sources"`

	// VaultPullIntervalMinutes controls periodic pull of external .md edits
	// back into the DB. 0 disables periodic pull. Min 1 when > 0.
	VaultPullIntervalMinutes int `json:"vault_pull_interval_minutes"`

	// IngestPdfBinary is the path to the pdftotext binary. Default: "pdftotext".
	IngestPdfBinary string `json:"ingest_pdf_binary"`

	// IngestYoutubeBinary is the path to yt-dlp. Default: "yt-dlp".
	IngestYoutubeBinary string `json:"ingest_youtube_binary"`

	// IngestHTTPTimeoutSec caps URL fetches. Default 30.
	IngestHTTPTimeoutSec int `json:"ingest_http_timeout_sec"`
}

// Config holds the stratus configuration.
type Config struct {
	Port                     int         `json:"port"`
	DevMode                  bool        `json:"dev_mode,omitempty"`
	DataDir                  string      `json:"data_dir"`
	ProjectRoot              string      `json:"project_root"`
	Language                 string      `json:"language"`
	LLM                      LLMConfig   `json:"llm"`
	Vexor                    VexorConfig `json:"vexor"`
	STT                      STTConfig   `json:"stt"`
	Voice                    VoiceConfig `json:"voice"`
	SyncState                *SyncState  `json:"sync_state,omitempty"`
	MetricsBroadcastInterval int         `json:"metrics_broadcast_interval"`
	Wiki                     WikiConfig  `json:"wiki"`
	// DailyTokenBudget caps LLM tokens per day across all subsystems.
	DailyTokenBudget int         `json:"daily_token_budget"`
	Learn            LearnConfig `json:"learn"`
	// Questions configures how Claude's questions to the user are held for the dashboard.
	Questions QuestionsConfig `json:"questions"`
	// Worktree configures the dependency setup of a flow's worktree.
	Worktree WorktreeConfig `json:"worktree"`
	// Verify configures the command the Stop hook runs once a flow's plan tasks are all done.
	Verify VerifyConfig `json:"verify"`
	// Cost sets the thresholds of the cost alerts; 0 switches each off.
	Cost CostConfig `json:"cost"`
}

// Bounds of WorktreeConfig.SetupCommands.
const (
	MaxSetupCommands     = 10
	MaxSetupCommandRunes = 300
)

// WorktreeConfig configures how a flow's worktree is prepared.
type WorktreeConfig struct {
	// SetupCommands run in the worktree root after it is created, in place of the detected
	// dependency installs. Default none: Stratus detects them from lock files.
	SetupCommands []string `json:"setup_commands"`
}

// ValidateWorktreeConfig rejects more than 10 setup commands, an entry with a line break, and
// an entry that is empty or longer than 300 characters after trimming.
func ValidateWorktreeConfig(w WorktreeConfig) error {
	if len(w.SetupCommands) > MaxSetupCommands {
		return fmt.Errorf("setup_commands may list at most %d commands, got %d", MaxSetupCommands, len(w.SetupCommands))
	}
	for i, c := range w.SetupCommands {
		if strings.ContainsAny(c, "\r\n") {
			return fmt.Errorf("setup_commands[%d] must be a single line", i)
		}
		if n := utf8.RuneCountInString(strings.TrimSpace(c)); n < 1 || n > MaxSetupCommandRunes {
			return fmt.Errorf("setup_commands[%d] must be 1 to %d characters, got %d", i, MaxSetupCommandRunes, n)
		}
	}
	return nil
}

// Bounds of VerifyConfig.
const (
	MaxVerifyCommandRunes = 300
	MinVerifyTimeout      = 10
	MaxVerifyTimeout      = 1800
	DefaultVerifyTimeout  = 300
)

// VerifyConfig configures the verification run when a flow's plan tasks are all done.
type VerifyConfig struct {
	// Command is run with sh -c in the session's working directory; empty switches the run off.
	Command string `json:"command"`
	// TimeoutSeconds kills the command after that long; 0 means DefaultVerifyTimeout.
	TimeoutSeconds int `json:"timeout_seconds"`
}

// EffectiveTimeout is the limit in seconds the command runs under.
func (v VerifyConfig) EffectiveTimeout() int {
	if v.TimeoutSeconds == 0 {
		return DefaultVerifyTimeout
	}
	return v.TimeoutSeconds
}

// ValidateVerifyConfig rejects a command with a line break or over 300 characters, and a limit
// that is neither 0 (the default) nor between 10 and 1800 seconds.
func ValidateVerifyConfig(v VerifyConfig) error {
	if strings.ContainsAny(v.Command, "\r\n") {
		return fmt.Errorf("command must be a single line")
	}
	if n := utf8.RuneCountInString(v.Command); n > MaxVerifyCommandRunes {
		return fmt.Errorf("command must be at most %d characters, got %d", MaxVerifyCommandRunes, n)
	}
	if v.TimeoutSeconds != 0 && (v.TimeoutSeconds < MinVerifyTimeout || v.TimeoutSeconds > MaxVerifyTimeout) {
		return fmt.Errorf("timeout_seconds must be 0 (default %d) or between %d and %d, got %d",
			DefaultVerifyTimeout, MinVerifyTimeout, MaxVerifyTimeout, v.TimeoutSeconds)
	}
	return nil
}

// Bounds of CostConfig.
const (
	MaxCostUSD            = 10000
	MaxFiveHourPercentage = 100
)

// CostConfig sets when the cost alerts fire; 0 switches an alert off.
type CostConfig struct {
	// SessionUSD is the cost of one session above which it is flagged.
	SessionUSD float64 `json:"session_usd"`
	// FlowUSD is the summed cost of a running flow's sessions above which it is flagged.
	FlowUSD float64 `json:"flow_usd"`
	// FiveHourPercent is the use of the subscription's five-hour window from which it is flagged.
	FiveHourPercent int `json:"five_hour_percent"`
}

// ValidateCostConfig rejects an amount that is not between 0 and 10 000 (NaN and infinity
// included) and a percentage that is not between 0 and 100.
func ValidateCostConfig(c CostConfig) error {
	for _, f := range []struct {
		name string
		v    float64
	}{{"session_usd", c.SessionUSD}, {"flow_usd", c.FlowUSD}} {
		if math.IsNaN(f.v) || f.v < 0 || f.v > MaxCostUSD {
			return fmt.Errorf("%s must be between 0 and %d, got %v", f.name, MaxCostUSD, f.v)
		}
	}
	if c.FiveHourPercent < 0 || c.FiveHourPercent > MaxFiveHourPercentage {
		return fmt.Errorf("five_hour_percent must be between 0 and %d, got %d", MaxFiveHourPercentage, c.FiveHourPercent)
	}
	return nil
}

// Bounds of QuestionsConfig.WaitSeconds.
const (
	MinQuestionsWaitSeconds = 0
	MaxQuestionsWaitSeconds = 600
)

// QuestionsConfig configures the open questions Claude asks the user.
type QuestionsConfig struct {
	// WaitSeconds is how long a hook holds a question for the dashboard before the
	// terminal shows it. 0 never holds. Default 60, max 600.
	WaitSeconds int `json:"wait_seconds"`
}

// ValidateQuestionsConfig rejects a wait_seconds outside 0..600.
func ValidateQuestionsConfig(q QuestionsConfig) error {
	if q.WaitSeconds < MinQuestionsWaitSeconds || q.WaitSeconds > MaxQuestionsWaitSeconds {
		return fmt.Errorf("wait_seconds must be between %d and %d", MinQuestionsWaitSeconds, MaxQuestionsWaitSeconds)
	}
	return nil
}

// ValidLanguage returns true if s is a supported UI language code.
// Supported values: "en", "sk".
func ValidLanguage(s string) bool {
	return s == "en" || s == "sk"
}

type VexorConfig struct {
	BinaryPath      string `json:"binary_path"`
	Model           string `json:"model"`
	TimeoutSec      int    `json:"timeout_sec"`
	IndexTimeoutSec int    `json:"index_timeout_sec"`
	// IndexIntervalMin is the shortest time between two automatic reindex runs.
	IndexIntervalMin int `json:"index_interval_min"`
}

// IndexInterval returns the shortest time between two automatic reindex runs;
// 30 minutes when IndexIntervalMin is not positive.
func (c VexorConfig) IndexInterval() time.Duration {
	if c.IndexIntervalMin <= 0 {
		return 30 * time.Minute
	}
	return time.Duration(c.IndexIntervalMin) * time.Minute
}

type STTConfig struct {
	Endpoint string `json:"endpoint"`
	Model    string `json:"model"`
	// Language is the ISO-639-1 code sent to Whisper; empty means auto-detect.
	Language string `json:"language"`
	// APIKey is sent as a Bearer token. It is write-only: no API answer contains it.
	APIKey string `json:"api_key,omitempty"`
	// APIKeyFile names a file holding the key, read on each request, so a .stratus.json kept in
	// git carries no key. "~/" is the user's home; APIKey wins when both are set.
	APIKeyFile string `json:"api_key_file,omitempty"`
}

// Key returns the transcription key: APIKey, else the content of APIKeyFile, else "".
func (c STTConfig) Key() (string, error) { return voiceKey(c.APIKey, c.APIKeyFile) }

// VoiceConfig configures voice mode: the OpenAI-compatible speech endpoint that reads
// replies aloud and the pause that ends a spoken sentence.
type VoiceConfig struct {
	TTSEndpoint string `json:"tts_endpoint"`
	TTSModel    string `json:"tts_model"`
	TTSVoice    string `json:"tts_voice"`
	// TTSAPIKey is sent as a Bearer token. It is write-only: no API answer contains it.
	TTSAPIKey string `json:"tts_api_key,omitempty"`
	// TTSAPIKeyFile is the file holding the speech key, as STTConfig.APIKeyFile.
	TTSAPIKeyFile string `json:"tts_api_key_file,omitempty"`
	// SilenceMS is the pause in milliseconds that ends a spoken sentence. Default 800, 300..3000.
	SilenceMS int `json:"silence_ms"`
}

// TTSKey returns the speech key: TTSAPIKey, else the content of TTSAPIKeyFile, else "".
func (c VoiceConfig) TTSKey() (string, error) { return voiceKey(c.TTSAPIKey, c.TTSAPIKeyFile) }

// voiceKey returns key, or when it is empty the trimmed content of file ("~/" is the home).
func voiceKey(key, file string) (string, error) {
	if key != "" || file == "" {
		return key, nil
	}
	path := file
	if rest, ok := strings.CutPrefix(file, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("read key file %s: %w", file, err)
		}
		path = filepath.Join(home, rest)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read key file: %w", err)
	}
	return strings.TrimSpace(string(raw)), nil
}

// Bounds of the transcription and speech settings.
const (
	MaxVoiceEndpointRunes = 300
	MaxVoiceNameRunes     = 200
	MaxVoiceKeyRunes      = 500
	MinVoiceSilenceMS     = 300
	MaxVoiceSilenceMS     = 3000
)

var voiceLanguagePattern = regexp.MustCompile(`^[a-z]{2}$`)

// ValidateVoiceSettings checks the transcription and speech settings and names the field it
// rejects as the voice settings API does (stt.endpoint, tts.voice, silence_ms, ...): an
// endpoint must be "" (off) or an absolute http(s) URL of at most 300 characters; a model and the voice
// 1 to 200 characters on one line; the language "" (auto-detect) or two lowercase letters;
// a key at most 500 characters; a key file "" or an absolute or "~/" path of at most 300
// characters on one line; silence_ms 300..3000.
func ValidateVoiceSettings(stt STTConfig, voice VoiceConfig) error {
	for _, err := range []error{
		validateVoiceEndpoint("stt.endpoint", stt.Endpoint),
		validateVoiceName("stt.model", stt.Model),
		validateVoiceLanguage(stt.Language),
		validateVoiceKey("stt.api_key", stt.APIKey),
		validateVoiceKeyFile("stt.api_key_file", stt.APIKeyFile),
		validateVoiceEndpoint("tts.endpoint", voice.TTSEndpoint),
		validateVoiceName("tts.model", voice.TTSModel),
		validateVoiceName("tts.voice", voice.TTSVoice),
		validateVoiceKey("tts.api_key", voice.TTSAPIKey),
		validateVoiceKeyFile("tts.api_key_file", voice.TTSAPIKeyFile),
	} {
		if err != nil {
			return err
		}
	}
	if voice.SilenceMS < MinVoiceSilenceMS || voice.SilenceMS > MaxVoiceSilenceMS {
		return fmt.Errorf("silence_ms must be between %d and %d", MinVoiceSilenceMS, MaxVoiceSilenceMS)
	}
	return nil
}

func validateVoiceEndpoint(field, endpoint string) error {
	if endpoint == "" {
		return nil // off: transcription or speech answers 503 until an endpoint is set
	}
	if n := utf8.RuneCountInString(endpoint); n > MaxVoiceEndpointRunes {
		return fmt.Errorf("%s must be at most %d characters, got %d", field, MaxVoiceEndpointRunes, n)
	}
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s must be an absolute http or https URL", field)
	}
	return nil
}

func validateVoiceName(field, name string) error {
	if strings.ContainsAny(name, "\r\n") {
		return fmt.Errorf("%s must be a single line", field)
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(name)); n < 1 || n > MaxVoiceNameRunes {
		return fmt.Errorf("%s must be 1 to %d characters, got %d", field, MaxVoiceNameRunes, n)
	}
	return nil
}

func validateVoiceLanguage(language string) error {
	if language != "" && !voiceLanguagePattern.MatchString(language) {
		return errors.New(`stt.language must be "" (auto-detect) or two lowercase letters`)
	}
	return nil
}

func validateVoiceKey(field, key string) error {
	if utf8.RuneCountInString(key) > MaxVoiceKeyRunes {
		return fmt.Errorf("%s must be at most %d characters", field, MaxVoiceKeyRunes)
	}
	return nil
}

func validateVoiceKeyFile(field, file string) error {
	if file == "" {
		return nil
	}
	if strings.ContainsAny(file, "\r\n") || utf8.RuneCountInString(file) > MaxVoiceEndpointRunes ||
		!(strings.HasPrefix(file, "/") || strings.HasPrefix(file, "~/")) {
		return fmt.Errorf("%s must be an absolute or ~/ path of at most %d characters on one line", field, MaxVoiceEndpointRunes)
	}
	return nil
}

// localSTTPort is the host port of the shared speaches container that serve starts.
const localSTTPort = "8011"

// PointsAtLocalSTT reports whether endpoint is the shared local speaches container: host
// localhost, 127.0.0.1 or ::1 and port 8011.
func PointsAtLocalSTT(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Port() != localSTTPort {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

func Default() Config {
	home, _ := os.UserHomeDir()
	wd, _ := os.Getwd()
	return Config{
		Port:        41777,
		DataDir:     filepath.Join(home, ".stratus", "data"),
		ProjectRoot: wd,
		Language:    "en",
		LLM: LLMConfig{
			Timeout:     120,
			MaxTokens:   16384,
			Temperature: 0.7,
			MaxRetries:  3,
		},
		Vexor: VexorConfig{
			BinaryPath:       "vexor",
			Model:            "nomic-embed-text-v1.5",
			TimeoutSec:       15,
			IndexTimeoutSec:  600,
			IndexIntervalMin: 30,
		},
		STT: STTConfig{
			Endpoint: "http://localhost:8011",
			Model:    "matoog/whisper-large-v3-turbo-sk-ct2",
			Language: "sk",
		},
		Voice: VoiceConfig{
			TTSEndpoint: "http://localhost:8011",
			TTSModel:    "speaches-ai/piper-sk_SK-lili-medium",
			TTSVoice:    "lili",
			SilenceMS:   800,
		},
		MetricsBroadcastInterval: 30,
		Wiki: WikiConfig{
			Enabled:            false,
			IngestOnEvent:      true,
			MaxPagesPerIngest:  20,
			StalenessThreshold: 0.7,
			MaxPageSizeTokens:  4096,
			VaultPath:          "",
			VaultSyncOnSave:    true,
			OnboardingDepth:    "standard",
			OnboardingMaxPages: 20,

			InboxWatcherEnabled:      true,
			InboxDir:                 "00-Inbox",
			LinkSuggesterEnabled:     true,
			ClusterSynthesisEnabled:  true,
			ClusterIntervalMinutes:   360,
			ClusterMinSources:        5,
			VaultPullIntervalMinutes: 5,
			IngestPdfBinary:          "pdftotext",
			IngestYoutubeBinary:      "yt-dlp",
			IngestHTTPTimeoutSec:     30,
		},
		DailyTokenBudget: 2000000,
		Learn: LearnConfig{
			PipelineTimeoutSec: 180,
		},
		Questions: QuestionsConfig{WaitSeconds: 60},
	}
}

// writeMu serializes every write of a project .stratus.json made by this
// process. It is an in-process lock only: it does not cover other processes
// (the `stratus init`/`refresh` CLI, an editor), which must reload the file
// right before they save.
var writeMu sync.Mutex

// WithWriteLock runs fn while holding the process-wide .stratus.json write
// lock. Use it around a read-modify-write of the file (and of the in-memory
// Config that mirrors it) so no Save lands in between. The lock is in-process
// only; it does not exclude other processes writing the file. Config.Save and SavePort
// take the lock themselves: never call them from inside fn, use
// Config.SaveLocked there.
func WithWriteLock(fn func() error) error {
	writeMu.Lock()
	defer writeMu.Unlock()
	return fn()
}

// Save writes the config to path. It takes the write lock and marshals c while
// holding it, so a concurrent WithWriteLock caller that updates c (for example
// a profile save) is never overwritten by an older copy. Do not call it from
// inside WithWriteLock; use SaveLocked. The lock is in-process only: another
// process (stratus init/refresh) can still write the file concurrently.
func (c *Config) Save(path string) error {
	writeMu.Lock()
	defer writeMu.Unlock()
	return c.SaveLocked(path)
}

// SaveLocked is Save for callers that already hold the write lock.
//
// The top-level sections of the existing file that Config does not own (the
// sections of removed features, such as "insight") are written back unchanged,
// after the struct's own keys and sorted by name. A missing or unreadable file,
// or one that is not a JSON object, is replaced by the struct alone.
func (c *Config) SaveLocked(path string) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	if kept := unownedSections(path); len(kept) > 0 {
		data, err = appendSections(data, kept)
		if err != nil {
			return fmt.Errorf("keep unknown sections of %s: %w", path, err)
		}
	}
	return WriteFileAtomic(path, data)
}

// SaveSection rewrites one top-level key of the JSON object at path and keeps
// every other key, in its order. It takes the write lock. A nil or empty value
// removes the key; removing a key of a missing file creates nothing. A file
// that is not a JSON object is an error and stays untouched. Use it for a
// section Config does not own, such as "roles"; SaveLocked keeps those.
func SaveSection(path, key string, value json.RawMessage) error {
	value = bytes.TrimSpace(value)
	if len(value) > 0 && !json.Valid(value) {
		return fmt.Errorf("save section %q of %s: value is not valid JSON", key, path)
	}
	writeMu.Lock()
	defer writeMu.Unlock()

	names, sections, err := readSections(path)
	if err != nil {
		return fmt.Errorf("save section %q: %w", key, err)
	}
	_, present := sections[key]
	switch {
	case len(value) == 0 && !present:
		return nil
	case len(value) == 0:
		delete(sections, key)
		for i, name := range names {
			if name == key {
				names = append(names[:i], names[i+1:]...)
				break
			}
		}
	case !present:
		names = append(names, key)
		sections[key] = value
	default:
		sections[key] = value
	}

	var out bytes.Buffer
	out.WriteString("{")
	for i, name := range names {
		encoded, err := json.Marshal(name)
		if err != nil {
			return fmt.Errorf("save section %q: encode key %q: %w", key, name, err)
		}
		if i > 0 {
			out.WriteString(",")
		}
		out.WriteString("\n  ")
		out.Write(encoded)
		out.WriteString(": ")
		if err := json.Indent(&out, sections[name], "  ", "  "); err != nil {
			return fmt.Errorf("save section %q: indent %q: %w", key, name, err)
		}
	}
	if len(names) > 0 {
		out.WriteString("\n")
	}
	out.WriteString("}")
	return WriteFileAtomic(path, out.Bytes())
}

// readSections reads the top-level keys of the JSON object at path, in file
// order, with their raw values. A missing or empty file has none.
func readSections(path string) ([]string, map[string]json.RawMessage, error) {
	sections := map[string]json.RawMessage{}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) || (err == nil && len(bytes.TrimSpace(raw)) == 0) {
		return nil, sections, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", path, err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, nil, fmt.Errorf("%s is not a JSON object", path)
	}
	var names []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, nil, fmt.Errorf("parse %s: %w", path, err)
		}
		name, _ := tok.(string)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, nil, fmt.Errorf("parse %s: %w", path, err)
		}
		if _, dup := sections[name]; !dup {
			names = append(names, name)
		}
		sections[name] = value
	}
	if _, err := dec.Token(); err != nil {
		return nil, nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return names, sections, nil
}

// ownedKeys returns the lower-cased json names of Config's top-level fields.
func ownedKeys() map[string]bool {
	t := reflect.TypeOf(Config{})
	keys := make(map[string]bool, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		keys[strings.ToLower(name)] = true
	}
	return keys
}

// unownedSections reads the top-level keys of the JSON object at path that
// Config does not own. A key counts as owned when it equals an owned name
// case-insensitively, as encoding/json matches keys on Load. It returns nil
// when the file cannot be read or is not a JSON object.
func unownedSections(path string) map[string]json.RawMessage {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var all map[string]json.RawMessage
	if json.Unmarshal(raw, &all) != nil {
		return nil
	}
	owned := ownedKeys()
	for key := range all {
		if owned[strings.ToLower(key)] {
			delete(all, key)
		}
	}
	return all
}

// appendSections adds the kept sections, sorted by name, to the end of the
// indented JSON object in data.
func appendSections(data []byte, kept map[string]json.RawMessage) ([]byte, error) {
	names := make([]string, 0, len(kept))
	for name := range kept {
		names = append(names, name)
	}
	sort.Strings(names)

	out := bytes.TrimSuffix(data, []byte("\n}"))
	if len(out) == len(data) {
		return nil, errors.New("encoded config is not an indented object")
	}
	out = append([]byte(nil), out...)
	for _, name := range names {
		key, err := json.Marshal(name)
		if err != nil {
			return nil, fmt.Errorf("encode key %q: %w", name, err)
		}
		var value bytes.Buffer
		if err := json.Indent(&value, kept[name], "  ", "  "); err != nil {
			return nil, fmt.Errorf("indent section %q: %w", name, err)
		}
		out = append(out, ",\n  "...)
		out = append(out, key...)
		out = append(out, ": "...)
		out = append(out, value.Bytes()...)
	}
	return append(out, "\n}"...), nil
}

// WriteFileAtomic replaces path through a unique temp file in the same
// directory. It keeps the mode of an existing file; a new file is private
// (0600) because .stratus.json can hold API keys. If path is a symlink the
// link target is replaced and the link stays (dotfile managers). Callers must
// hold the write lock (WithWriteLock, Save and SavePort do).
func WriteFileAtomic(path string, data []byte) error {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	mode := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file for %s: %w", path, err)
	}
	fail := func(step string, err error) error {
		tmp.Close()
		os.Remove(tmp.Name())
		return fmt.Errorf("%s %s: %w", step, path, err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fail("write", err)
	}
	if err := tmp.Chmod(mode); err != nil {
		return fail("set mode of", err)
	}
	if err := tmp.Sync(); err != nil {
		return fail("sync", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return fmt.Errorf("close temp file for %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}

// SavePort updates the "port" field in an existing .stratus.json file
// using a targeted text replacement to preserve field ordering and formatting.
// If the file doesn't exist or has no port field, it falls back to a full
// Load+Save cycle.
func SavePort(path string, port int) error {
	writeMu.Lock()
	defer writeMu.Unlock()
	data, err := os.ReadFile(path)
	if err != nil {
		cfg := Default()
		cfg.Port = port
		return cfg.SaveLocked(path)
	}
	// Try targeted replacement of the existing port value.
	re := regexp.MustCompile(`("port"\s*:\s*)\d+`)
	if re.Match(data) {
		updated := re.ReplaceAll(data, []byte(fmt.Sprintf("${1}%d", port)))
		return WriteFileAtomic(path, updated)
	}
	// No port field found — load, set, and save.
	cfg := Load()
	cfg.Port = port
	return cfg.SaveLocked(path)
}

func (c Config) ProjectDataDir() string {
	absRoot, err := filepath.Abs(c.ProjectRoot)
	if err != nil {
		absRoot = c.ProjectRoot
	}
	absRoot = filepath.Clean(absRoot)
	if resolved, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = resolved
	}
	sum := sha256.Sum256([]byte(absRoot))
	hash := hex.EncodeToString(sum[:])[:12]
	return filepath.Join(c.DataDir, hash)
}

func Load() Config {
	cfg := Default()

	// Load .stratus.json — walk up from cwd to find it (like git does).
	if data, path := findStratusJSON(); data != nil {
		_ = json.Unmarshal(data, &cfg)
		applyLegacyDailyTokenBudget(data, &cfg)
		// If project_root is not set in JSON, derive it from the file location.
		if cfg.ProjectRoot == "" || cfg.ProjectRoot == Default().ProjectRoot {
			cfg.ProjectRoot = filepath.Dir(path)
		}
	}

	// Env vars override JSON values.
	if v := os.Getenv("STRATUS_DATA_DIR"); v != "" {
		cfg.DataDir = v
	}
	if v := os.Getenv("STRATUS_PORT"); v != "" {
		if port, err := strconv.Atoi(v); err == nil && port > 0 {
			cfg.Port = port
		}
	}
	if v := os.Getenv("STRATUS_DEV"); v != "" {
		cfg.DevMode = strings.EqualFold(v, "true") || v == "1"
	}

	return cfg
}

// applyLegacyDailyTokenBudget honours the budget stored under the removed
// "evolution" block when the top-level key is absent, so existing configs keep
// their limit.
func applyLegacyDailyTokenBudget(data []byte, cfg *Config) {
	var raw struct {
		DailyTokenBudget *int `json:"daily_token_budget"`
		Evolution        struct {
			DailyTokenBudget int `json:"daily_token_budget"`
		} `json:"evolution"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return
	}
	if raw.DailyTokenBudget == nil && raw.Evolution.DailyTokenBudget > 0 {
		cfg.DailyTokenBudget = raw.Evolution.DailyTokenBudget
	}
}

// findStratusJSON walks up from the current working directory looking for
// .stratus.json. Returns the file contents and its absolute path, or nil if
// not found.
func findStratusJSON() ([]byte, string) {
	dir, err := os.Getwd()
	if err != nil {
		return nil, ""
	}
	for {
		p := filepath.Join(dir, ".stratus.json")
		if data, err := os.ReadFile(p); err == nil {
			return data, p
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, ""
		}
		dir = parent
	}
}
