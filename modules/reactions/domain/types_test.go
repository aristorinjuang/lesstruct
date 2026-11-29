package reactions_test

import (
	"testing"

	reactiondomain "github.com/aristorinjuang/lesstruct/modules/reactions/domain"
	"github.com/stretchr/testify/assert"
)

func TestConfig_IsPostTypeAllowed(t *testing.T) {
	tests := []struct {
		name     string
		config   reactiondomain.Config
		postType string
		expected bool
	}{
		{
			name:     "success - empty list allows post",
			config:   reactiondomain.Config{},
			postType: "post",
			expected: true,
		},
		{
			name:     "success - empty list blocks page",
			config:   reactiondomain.Config{},
			postType: "page",
			expected: false,
		},
		{
			name: "success - allowlist match",
			config: reactiondomain.Config{
				PostTypes: []string{"post"},
			},
			postType: "post",
			expected: true,
		},
		{
			name: "success - allowlist miss",
			config: reactiondomain.Config{
				PostTypes: []string{"post"},
			},
			postType: "page",
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.config.IsPostTypeAllowed(tt.postType))
		})
	}
}

func TestConfig_EffectiveMaxClaps(t *testing.T) {
	tests := []struct {
		name     string
		config   reactiondomain.Config
		expected int
	}{
		{
			name:     "success - zero falls back to default",
			config:   reactiondomain.Config{},
			expected: reactiondomain.DefaultMaxClaps,
		},
		{
			name: "success - negative falls back to default",
			config: reactiondomain.Config{
				MaxClaps: -1,
			},
			expected: reactiondomain.DefaultMaxClaps,
		},
		{
			name: "success - configured value wins",
			config: reactiondomain.Config{
				MaxClaps: 5,
			},
			expected: 5,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.config.EffectiveMaxClaps())
		})
	}
}

func TestReaction_IsMarked(t *testing.T) {
	tests := []struct {
		name     string
		reaction *reactiondomain.Reaction
		expected bool
	}{
		{
			name:     "success - nil is unmarked",
			reaction: nil,
			expected: false,
		},
		{
			name: "success - zero is unmarked",
			reaction: &reactiondomain.Reaction{
				ReadLaterAt: 0,
			},
			expected: false,
		},
		{
			name: "success - positive is marked",
			reaction: &reactiondomain.Reaction{
				ReadLaterAt: 1700000000,
			},
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.reaction.IsMarked())
		})
	}
}
