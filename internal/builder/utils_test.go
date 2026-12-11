package builder

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseGoVersion(t *testing.T) {
	cases := map[string]struct {
		input string
		want  string
	}{
		"patch release": {
			input: "go1.27.5",
			want:  "1.27.5",
		},
		"experiment suffix": {
			input: "go1.27.4-X:nodwarf5",
			want:  "1.27.4",
		},
		"minor release": {
			input: "go1.27",
			want:  "1.27",
		},
		"space separated": {
			input: "go 1.27.5",
			want:  "1.27.5",
		},
		"devel build": {
			input: "devel go1.28-abc",
			want:  "",
		},
		"empty": {
			input: "",
			want:  "",
		},
		"non-go string": {
			input: "python 3.12.0",
			want:  "",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.want, parseGoVersion(tc.input))
		})
	}
}

func TestGenerateGoMod(t *testing.T) {
	require.NotEmpty(t, goVersion)
	got := generateGoMod("playground")
	require.Equal(t, []byte("module playground\ngo "+goVersion), got)
}
