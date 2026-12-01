package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSplitArgs(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantFlags  []string
		wantPosits []string
	}{
		{
			name:       "config before positionals",
			args:       []string{"--config", "x.yml", "set", "abc", "123"},
			wantFlags:  []string{"--config", "x.yml"},
			wantPosits: []string{"set", "abc", "123"},
		},
		{
			name:       "config after positionals",
			args:       []string{"set", "abc", "123", "--config", "x.yml"},
			wantFlags:  []string{"--config", "x.yml"},
			wantPosits: []string{"set", "abc", "123"},
		},
		{
			name:       "equals form",
			args:       []string{"--config=x.yml", "--once"},
			wantFlags:  []string{"--config=x.yml", "--once"},
			wantPosits: nil,
		},
		{
			name:       "single dash",
			args:       []string{"-config", "x.yml", "-once"},
			wantFlags:  []string{"-config", "x.yml", "-once"},
			wantPosits: nil,
		},
		{
			name:       "trailing config without value",
			args:       []string{"list", "--config"},
			wantFlags:  []string{"--config"},
			wantPosits: []string{"list"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			flags, positionals := splitArgs(tt.args)
			assert.Equal(t, tt.wantFlags, flags)
			assert.Equal(t, tt.wantPosits, positionals)
		})
	}
}

func TestUnknownCommandFails(t *testing.T) {
	assert.Error(t, run([]string{"nonsense"}))
}

func TestNoCommandFails(t *testing.T) {
	assert.Error(t, run(nil))
}
