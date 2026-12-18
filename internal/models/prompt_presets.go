package models

import (
	json "encoding/json/v2"
	"errors"
	"strings"
)

type PromptPair struct {
	User      string `json:"user"`
	Assistant string `json:"assistant"`
}

type PromptPreset struct {
	Name   string       `json:"name"`
	System string       `json:"system"`
	Pairs  []PromptPair `json:"pairs"`
}

type PromptConfig struct {
	Active  string         `json:"active"`
	Presets []PromptPreset `json:"presets"`
}

// ParsePromptConfig validates the persisted dashboard contract and discards
// fields outside that contract.
func ParsePromptConfig(raw any) (*PromptConfig, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	if len(b) > 1<<20 {
		return nil, errors.New("Prompt presets exceed 1 MB")
	}
	var wire struct {
		Active  *string `json:"active"`
		Presets []struct {
			Name   string       `json:"name"`
			System *string      `json:"system"`
			Pairs  []PromptPair `json:"pairs"`
		} `json:"presets"`
	}
	if err := json.Unmarshal(b, &wire); err != nil || wire.Active == nil || wire.Presets == nil {
		return nil, errors.New("Invalid prompt presets")
	}
	config := &PromptConfig{Active: *wire.Active, Presets: make([]PromptPreset, 0, len(wire.Presets))}
	names := make(map[string]bool, len(wire.Presets))
	activeFound := len(wire.Presets) == 0 && config.Active == ""
	for _, p := range wire.Presets {
		if p.Name == "" || p.Name != strings.TrimSpace(p.Name) {
			return nil, errors.New("Enter a preset name")
		}
		key := strings.ToLower(p.Name)
		if names[key] {
			return nil, errors.New("Preset names must be unique")
		}
		names[key] = true
		if p.System == nil || p.Pairs == nil {
			return nil, errors.New("Invalid prompt preset")
		}
		for _, pair := range p.Pairs {
			if strings.TrimSpace(pair.User) == "" || strings.TrimSpace(pair.Assistant) == "" {
				return nil, errors.New("Complete both messages in each pair")
			}
		}
		config.Presets = append(config.Presets, PromptPreset{p.Name, *p.System, p.Pairs})
		activeFound = activeFound || config.Active == p.Name
	}
	if !activeFound {
		return nil, errors.New("Invalid active preset")
	}
	return config, nil
}
