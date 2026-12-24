package lang

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	judgefiles "github.com/ACM-VIT/valence/judge"
)

type Language struct {
	ID             string   `yaml:"id"`
	Name           string   `yaml:"name"`
	Source         string   `yaml:"source"`
	Artifact       string   `yaml:"artifact"`
	Compile        []string `yaml:"compile"`
	CompileLimits  Limits   `yaml:"compile_limits"`
	Run            []string `yaml:"run"`
	RunProcesses   int      `yaml:"run_processes"`
	RunFileSizeKiB int      `yaml:"run_file_size_kib"`
	Template       string   `yaml:"template"`
}

type Limits struct {
	CPUTimeMS   int `yaml:"cpu_time_ms"`
	WallTimeMS  int `yaml:"wall_time_ms"`
	MemoryKiB   int `yaml:"memory_kib"`
	Processes   int `yaml:"processes"`
	FileSizeKiB int `yaml:"file_size_kib"`
}

type Registry struct {
	byID map[string]Language
}

const maxFileSizeKiB = 64 * 1024

var (
	idPattern       = regexp.MustCompile(`^[a-z0-9][a-z0-9_+.-]{0,31}$`)
	filenamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
)

func Default() (*Registry, error) {
	registry, err := Parse([]byte(judgefiles.LanguagesYAML()))
	if err != nil {
		return nil, fmt.Errorf("judge/languages.yaml: %w", err)
	}
	return registry, nil
}

func Parse(data []byte) (*Registry, error) {
	var config struct {
		Languages []Language `yaml:"languages"`
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&config); err != nil {
		return nil, fmt.Errorf("decode language registry: %w", err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, errors.New("language registry must contain exactly one YAML document")
	}
	if len(config.Languages) == 0 {
		return nil, errors.New("language registry must contain at least one language")
	}

	byID := make(map[string]Language, len(config.Languages))
	for i, language := range config.Languages {
		if err := language.validate(); err != nil {
			return nil, fmt.Errorf("language %d (%q): %w", i+1, language.ID, err)
		}
		if _, exists := byID[language.ID]; exists {
			return nil, fmt.Errorf("duplicate language ID %q", language.ID)
		}
		byID[language.ID] = language
	}
	return &Registry{byID: byID}, nil
}

func (r *Registry) Get(id string) (Language, bool) {
	language, found := r.byID[id]
	language.Compile = slices.Clone(language.Compile)
	language.Run = slices.Clone(language.Run)
	return language, found
}

func (r *Registry) IDs() []string {
	ids := make([]string, 0, len(r.byID))
	for id := range r.byID {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (l Language) validate() error {
	switch {
	case !idPattern.MatchString(l.ID):
		return fmt.Errorf("id must match %s", idPattern)
	case strings.TrimSpace(l.Name) == "":
		return errors.New("name is required")
	case !filenamePattern.MatchString(l.Source):
		return errors.New("source must be a plain filename")
	case strings.TrimSpace(l.Template) == "":
		return errors.New("template is required")
	case l.RunProcesses < 1 || l.RunProcesses > math.MaxInt32:
		return errors.New("run_processes must be a positive 32-bit integer")
	case l.RunFileSizeKiB < 1 || l.RunFileSizeKiB > maxFileSizeKiB:
		return fmt.Errorf("run_file_size_kib must be between 1 and %d", maxFileSizeKiB)
	}
	if err := validateCommand(l.Run); err != nil {
		return fmt.Errorf("run: %w", err)
	}
	if l.Compile == nil {
		if l.Artifact != "" || l.CompileLimits != (Limits{}) {
			return errors.New("artifact and compile_limits require a compile command")
		}
		return nil
	}
	if err := validateCommand(l.Compile); err != nil {
		return fmt.Errorf("compile: %w", err)
	}
	if !filenamePattern.MatchString(l.Artifact) || l.Artifact == l.Source {
		return errors.New("artifact must be a plain filename distinct from source")
	}
	return l.CompileLimits.validate()
}

func (l Limits) validate() error {
	for _, limit := range []struct {
		name  string
		value int
	}{
		{"cpu_time_ms", l.CPUTimeMS},
		{"wall_time_ms", l.WallTimeMS},
		{"memory_kib", l.MemoryKiB},
		{"processes", l.Processes},
	} {
		if limit.value < 1 || limit.value > math.MaxInt32 {
			return fmt.Errorf("compile_limits.%s must be a positive 32-bit integer", limit.name)
		}
	}
	if l.FileSizeKiB < 1 || l.FileSizeKiB > maxFileSizeKiB {
		return fmt.Errorf("compile_limits.file_size_kib must be between 1 and %d", maxFileSizeKiB)
	}
	return nil
}

func validateCommand(argv []string) error {
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return errors.New("command must include an executable")
	}
	clean := path.Clean(argv[0])
	absolute := path.IsAbs(clean) && clean != "/"
	workspace := strings.HasPrefix(argv[0], "./") && clean != "." && clean != ".." && !strings.HasPrefix(clean, "../")
	if !absolute && !workspace {
		return errors.New("executable must be an absolute path or a path starting with ./ inside the sandbox workspace")
	}
	for _, arg := range argv {
		if strings.ContainsRune(arg, 0) {
			return errors.New("command arguments must not contain NUL bytes")
		}
	}
	return nil
}
