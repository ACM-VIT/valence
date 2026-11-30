package config

import "slices"

// Source loads a complete service configuration.
type Source interface {
	Load() (Config, error)
}

// ValueSource returns a configuration supplied by the caller, without reading
// the process environment.
type ValueSource struct {
	Value Config
}

func (s ValueSource) Load() (Config, error) {
	value := s.Value
	value.GoogleAllowedDomains = slices.Clone(value.GoogleAllowedDomains)
	return value, nil
}

var (
	_ Source = EnvSource{}
	_ Source = ValueSource{}
)
