package builder

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/x1unix/go-playground/internal/builder/storage"
)

func TestParseCompilerOptions(t *testing.T) {
	cases := map[string]struct {
		input   string
		want    []string
		wantErr string
	}{
		"empty": {
			input: "",
			want:  nil,
		},
		"spaces and tabs only": {
			input: "   \t  \t ",
			want:  nil,
		},
		"max length whitespace only": {
			input: strings.Repeat(" ", maxCompilerOptionsLength),
			want:  nil,
		},
		"inline values": {
			input: `-gcflags='-N -l' -tags=debug -trimpath`,
			want:  []string{"-gcflags=-N -l", "-tags=debug", "-trimpath"},
		},
		"separate values": {
			input: `-ldflags "-s -w" -tags "prod,debug" -gcflags "-m=2 -l -N" -trimpath`,
			want:  []string{"-gcflags=-N -l -m=2", "-ldflags=-s -w", "-tags=debug,prod", "-trimpath"},
		},
		"escape analysis -m=1 canonicalizes to -m": {
			input: `-gcflags=-m=1`,
			want:  []string{"-gcflags=-m"},
		},
		"escape analysis -m=2": {
			input: `-gcflags="-m=2"`,
			want:  []string{"-gcflags=-m=2"},
		},
		"build tags with allowed chars and max 16": {
			input: `-tags=t1,t2,t3,t4,t5,t6,t7,t8,t9,t10,t11,t12,t13,t14,go1.22,my_tag.1`,
			want:  []string{"-tags=go1.22,my_tag.1,t1,t10,t11,t12,t13,t14,t2,t3,t4,t5,t6,t7,t8,t9"},
		},

		// Pre-trim raw input guards
		"exceeds max byte length": {
			input:   strings.Repeat(" ", maxCompilerOptionsLength+1),
			wantErr: "exceed maximum length",
		},
		"exceeds max byte length with flags": {
			input:   "-tags=" + strings.Repeat("a", maxCompilerOptionsLength),
			wantErr: "exceed maximum length",
		},
		"nul byte before trim": {
			input:   "  \x00  ",
			wantErr: "invalid control character",
		},
		"leading newline rejected before trim": {
			input:   "\n-trimpath",
			wantErr: "invalid control character",
		},
		"trailing carriage return rejected before trim": {
			input:   "-trimpath\r\n",
			wantErr: "invalid control character",
		},
		"embedded control char ESC": {
			input:   "-trimpath \x1b",
			wantErr: "invalid control character",
		},
		"DEL control char": {
			input:   "-trimpath\x7f",
			wantErr: "invalid control character",
		},
		"invalid utf-8": {
			input:   "-trimpath \xff",
			wantErr: "invalid UTF-8",
		},

		// Token count limits
		"too many outer tokens": {
			input:   strings.TrimSpace(strings.Repeat("-trimpath ", maxCompilerOptionTokens+1)),
			wantErr: "too many tokens",
		},
		"too many inner tokens in gcflags": {
			input:   "-gcflags='" + strings.TrimSpace(strings.Repeat("-N ", maxCompilerOptionTokens+1)) + "'",
			wantErr: "too many tokens",
		},
		"too many inner tokens in ldflags": {
			input:   "-ldflags='" + strings.TrimSpace(strings.Repeat("-s ", maxCompilerOptionTokens+1)) + "'",
			wantErr: "too many tokens",
		},
		"too many combined outer and inner tokens": {
			input:   "-trimpath -tags=a -gcflags '-N -l -m -a -b -c -d -e -f -g -h -i -j'",
			wantErr: "too many tokens",
		},
		"too many build tags": {
			input:   "-tags=a1,a2,a3,a4,a5,a6,a7,a8,a9,a10,a11,a12,a13,a14,a15,a16,a17",
			wantErr: "too many build tags",
		},

		// Quote and syntax errors
		"unterminated quote": {
			input:   `-gcflags="-N -l`,
			wantErr: "unterminated quoted string",
		},
		"unterminated escape": {
			input:   `-trimpath \`,
			wantErr: "unterminated escape sequence",
		},
		"missing value": {
			input:   "-gcflags",
			wantErr: `compiler option "-gcflags" requires a value`,
		},
		"empty inline value": {
			input:   "-gcflags=",
			wantErr: `compiler option "-gcflags" requires a value`,
		},
		"whitespace inline value": {
			input:   `-gcflags="   "`,
			wantErr: `compiler option "-gcflags" requires a value`,
		},
		"empty quoted separate value": {
			input:   `-gcflags ""`,
			wantErr: `compiler option "-gcflags" requires a value`,
		},
		"empty quotes before valid flag": {
			input:   `-gcflags "" -trimpath`,
			wantErr: `compiler option "-gcflags" requires a value`,
		},
		"unexpected value on trimpath": {
			input:   "-trimpath=true",
			wantErr: `compiler option "-trimpath" does not accept a value`,
		},
		"empty equals on trimpath": {
			input:   "-trimpath=",
			wantErr: `compiler option "-trimpath" does not accept a value`,
		},

		// Duplicate outer options
		"duplicate trimpath": {
			input:   "-trimpath -trimpath",
			wantErr: `duplicate compiler option "-trimpath"`,
		},
		"duplicate gcflags": {
			input:   "-gcflags=-N -gcflags=-l",
			wantErr: `duplicate compiler option "-gcflags"`,
		},
		"duplicate ldflags": {
			input:   "-ldflags=-s -ldflags=-w",
			wantErr: `duplicate compiler option "-ldflags"`,
		},
		"duplicate tags": {
			input:   "-tags=a -tags=b",
			wantErr: `duplicate compiler option "-tags"`,
		},

		// Duplicate / conflicting inner flags
		"duplicate gcflags -N": {
			input:   `-gcflags='-N -N'`,
			wantErr: `duplicate -gcflags option "-N"`,
		},
		"duplicate gcflags -l": {
			input:   `-gcflags='-l -l'`,
			wantErr: `duplicate -gcflags option "-l"`,
		},
		"repeated gcflags -m": {
			input:   `-gcflags='-m -m'`,
			wantErr: `duplicate or conflicting -gcflags option "-m"`,
		},
		"conflicting gcflags -m and -m=1": {
			input:   `-gcflags='-m -m=1'`,
			wantErr: `duplicate or conflicting -gcflags option "-m=1"`,
		},
		"conflicting gcflags -m=1 and -m=2": {
			input:   `-gcflags='-m=1 -m=2'`,
			wantErr: `duplicate or conflicting -gcflags option "-m=2"`,
		},
		"duplicate ldflags -s": {
			input:   `-ldflags='-s -s'`,
			wantErr: `duplicate -ldflags option "-s"`,
		},
		"duplicate ldflags -w": {
			input:   `-ldflags='-w -w'`,
			wantErr: `duplicate -ldflags option "-w"`,
		},
		"duplicate build tag": {
			input:   `-tags=debug,debug`,
			wantErr: `duplicate build tag "debug"`,
		},

		// Build tag validation
		"empty tag in middle": {
			input:   "-tags=a,,b",
			wantErr: "empty build tag",
		},
		"leading comma in tags": {
			input:   "-tags=,a",
			wantErr: "empty build tag",
		},
		"trailing comma in tags": {
			input:   "-tags=a,",
			wantErr: "empty build tag",
		},
		"whitespace in tags": {
			input:   `-tags="a b"`,
			wantErr: "invalid build tag",
		},
		"leading dash in tag": {
			input:   "-tags=-debug",
			wantErr: "invalid build tag",
		},
		"leading at in tag": {
			input:   "-tags=@args.txt",
			wantErr: "invalid build tag",
		},
		"special char in tag": {
			input:   "-tags=a;b",
			wantErr: "invalid build tag",
		},

		// Disallowed outer options, positional args, --, @file
		"unsupported -toolexec": {
			input:   "-toolexec=/tmp/evil",
			wantErr: `unsupported compiler option "-toolexec"`,
		},
		"unsupported -asmflags": {
			input:   `-asmflags="-trimpath"`,
			wantErr: `unsupported compiler option "-asmflags"`,
		},
		"double dash outer option": {
			input:   "--trimpath",
			wantErr: `unsupported compiler option "--trimpath"`,
		},
		"outer double dash separator": {
			input:   "-- -trimpath",
			wantErr: `unexpected compiler option argument "--"`,
		},
		"outer positional arg": {
			input:   "-trimpath main.go",
			wantErr: `unexpected compiler option argument "main.go"`,
		},
		"outer @-prefixed token": {
			input:   "@args.txt",
			wantErr: `unexpected compiler option argument "@args.txt"`,
		},
		"mixed valid and invalid outer": {
			input:   "-trimpath -exec=/bin/sh",
			wantErr: `unsupported compiler option "-exec"`,
		},

		// Package patterns
		"gcflags all pattern": {
			input:   `-gcflags='all=-N -l'`,
			wantErr: "package patterns are not supported in -gcflags",
		},
		"gcflags std pattern": {
			input:   `-gcflags='std=-N'`,
			wantErr: "package patterns are not supported in -gcflags",
		},
		"gcflags wildcard pattern": {
			input:   `-gcflags='./...=-m'`,
			wantErr: "package patterns are not supported in -gcflags",
		},
		"ldflags all pattern": {
			input:   `-ldflags='all=-s -w'`,
			wantErr: "package patterns are not supported in -ldflags",
		},

		// Security regression matrix: -gcflags
		"gcflags @-prefixed token": {
			input:   `-gcflags=@args.txt`,
			wantErr: `unsupported -gcflags option "@args.txt"`,
		},
		"gcflags --": {
			input:   `-gcflags='--'`,
			wantErr: `unsupported -gcflags option "--"`,
		},
		"gcflags positional arg": {
			input:   `-gcflags='-N foo'`,
			wantErr: `unsupported -gcflags option "foo"`,
		},
		"gcflags -B bounds check disable": {
			input:   `-gcflags='-N -B'`,
			wantErr: `unsupported -gcflags option "-B"`,
		},
		"gcflags -S assembly dump": {
			input:   `-gcflags='-S'`,
			wantErr: `unsupported -gcflags option "-S"`,
		},
		"gcflags -live": {
			input:   `-gcflags='-live'`,
			wantErr: `unsupported -gcflags option "-live"`,
		},
		"gcflags -d=bce": {
			input:   `-gcflags='-d=bce'`,
			wantErr: `unsupported -gcflags option "-d=bce"`,
		},
		"gcflags -m=3": {
			input:   `-gcflags='-m=3'`,
			wantErr: `unsupported -gcflags option "-m=3"`,
		},
		"gcflags -c concurrency": {
			input:   `-gcflags='-c=16'`,
			wantErr: `unsupported -gcflags option "-c=16"`,
		},
		"gcflags -o output override": {
			input:   `-gcflags='-o /tmp/pwn'`,
			wantErr: `unsupported -gcflags option "-o"`,
		},
		"gcflags -cpuprofile": {
			input:   `-gcflags='-cpuprofile=/tmp/p'`,
			wantErr: `unsupported -gcflags option "-cpuprofile=/tmp/p"`,
		},
		"gcflags -memprofile": {
			input:   `-gcflags='-memprofile=/tmp/p'`,
			wantErr: `unsupported -gcflags option "-memprofile=/tmp/p"`,
		},
		"gcflags -importcfg": {
			input:   `-gcflags='-importcfg=/etc/passwd'`,
			wantErr: `unsupported -gcflags option "-importcfg=/etc/passwd"`,
		},
		"gcflags -embedcfg": {
			input:   `-gcflags='-embedcfg=/etc/passwd'`,
			wantErr: `unsupported -gcflags option "-embedcfg=/etc/passwd"`,
		},
		"gcflags -coveragecfg": {
			input:   `-gcflags='-coveragecfg=/etc/passwd'`,
			wantErr: `unsupported -gcflags option "-coveragecfg=/etc/passwd"`,
		},
		"gcflags -pgoprofile": {
			input:   `-gcflags='-pgoprofile=/etc/passwd'`,
			wantErr: `unsupported -gcflags option "-pgoprofile=/etc/passwd"`,
		},
		"gcflags -asmhdr": {
			input:   `-gcflags='-asmhdr=/tmp/h'`,
			wantErr: `unsupported -gcflags option "-asmhdr=/tmp/h"`,
		},
		"gcflags -linkobj": {
			input:   `-gcflags='-linkobj=/tmp/o'`,
			wantErr: `unsupported -gcflags option "-linkobj=/tmp/o"`,
		},

		// Security regression matrix: -ldflags
		"ldflags @-prefixed token": {
			input:   `-ldflags=@args.txt`,
			wantErr: `unsupported -ldflags option "@args.txt"`,
		},
		"ldflags --": {
			input:   `-ldflags='--'`,
			wantErr: `unsupported -ldflags option "--"`,
		},
		"ldflags -linkmode=external": {
			input:   `-ldflags='-linkmode=external'`,
			wantErr: `unsupported -ldflags option "-linkmode=external"`,
		},
		"ldflags --linkmode=external": {
			input:   `-ldflags='--linkmode=external'`,
			wantErr: `unsupported -ldflags option "--linkmode=external"`,
		},
		"ldflags -extld": {
			input:   `-ldflags='-extld=/bin/sh'`,
			wantErr: `unsupported -ldflags option "-extld=/bin/sh"`,
		},
		"ldflags -extldflags": {
			input:   `-ldflags='-extldflags=-v'`,
			wantErr: `unsupported -ldflags option "-extldflags=-v"`,
		},
		"ldflags -extar": {
			input:   `-ldflags='-extar=/bin/sh'`,
			wantErr: `unsupported -ldflags option "-extar=/bin/sh"`,
		},
		"ldflags -asan": {
			input:   `-ldflags='-asan'`,
			wantErr: `unsupported -ldflags option "-asan"`,
		},
		"ldflags -msan": {
			input:   `-ldflags='-msan'`,
			wantErr: `unsupported -ldflags option "-msan"`,
		},
		"ldflags -X": {
			input:   `-ldflags='-X main.ver=1'`,
			wantErr: `unsupported -ldflags option "-X"`,
		},
		"ldflags -o output override": {
			input:   `-ldflags='-s -o /tmp/pwn'`,
			wantErr: `unsupported -ldflags option "-o"`,
		},
		"ldflags -cpuprofile": {
			input:   `-ldflags='-cpuprofile=/tmp/p'`,
			wantErr: `unsupported -ldflags option "-cpuprofile=/tmp/p"`,
		},
		"ldflags -memprofile": {
			input:   `-ldflags='-memprofile=/tmp/p'`,
			wantErr: `unsupported -ldflags option "-memprofile=/tmp/p"`,
		},
		"ldflags -importcfg": {
			input:   `-ldflags='-importcfg=/etc/passwd'`,
			wantErr: `unsupported -ldflags option "-importcfg=/etc/passwd"`,
		},
		"ldflags -tmpdir": {
			input:   `-ldflags='-tmpdir=/tmp/x'`,
			wantErr: `unsupported -ldflags option "-tmpdir=/tmp/x"`,
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := ParseCompilerOptions(tc.input)
			if tc.wantErr != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.wantErr)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestParseCompilerOptions_Canonicalization(t *testing.T) {
	groups := map[string]struct {
		inputs []string
		want   []string
	}{
		"gcflags ordering and quoting": {
			inputs: []string{
				`-gcflags='-N -l'`,
				`-gcflags="-l -N"`,
				`-gcflags "-l -N"`,
				`-gcflags '-N -l'`,
				`  -gcflags="-l   -N"  `,
			},
			want: []string{"-gcflags=-N -l"},
		},
		"gcflags escape analysis -m vs -m=1": {
			inputs: []string{
				`-gcflags=-m`,
				`-gcflags=-m=1`,
				`-gcflags '-m=1'`,
				`-gcflags "-m"`,
			},
			want: []string{"-gcflags=-m"},
		},
		"ldflags ordering and forms": {
			inputs: []string{
				`-ldflags='-s -w'`,
				`-ldflags="-w -s"`,
				`-ldflags "-w -s"`,
			},
			want: []string{"-ldflags=-s -w"},
		},
		"full option combination order independence": {
			inputs: []string{
				`-trimpath -tags=beta,alpha -ldflags "-w -s" -gcflags='-m=1 -l -N'`,
				`-gcflags="-N -l -m" -ldflags='-s -w' -tags alpha,beta -trimpath`,
				`-ldflags=-w\ -s -trimpath -gcflags "-l -m -N" -tags=alpha,beta`,
			},
			want: []string{"-gcflags=-N -l -m", "-ldflags=-s -w", "-tags=alpha,beta", "-trimpath"},
		},
	}

	programFiles := map[string][]byte{
		"main.go": []byte("package main\nfunc main() {}\n"),
		"go.mod":  []byte("module app\n"),
	}
	testFiles := map[string][]byte{
		"main_test.go": []byte("package main\nimport \"testing\"\nfunc TestX(t *testing.T) {}\n"),
		"go.mod":       []byte("module app\n"),
	}

	for name, group := range groups {
		t.Run(name, func(t *testing.T) {
			var wantProgramID, wantTestID storage.ArtifactID
			for i, raw := range group.inputs {
				got, err := ParseCompilerOptions(raw)
				require.NoError(t, err, "input %q", raw)
				require.Equal(t, group.want, got, "input %q", raw)

				progID, err := storage.GetArtifactID(programFiles, got...)
				require.NoError(t, err)
				testID, err := storage.GetArtifactID(testFiles, got...)
				require.NoError(t, err)

				if i == 0 {
					wantProgramID = progID
					wantTestID = testID
				} else {
					require.Equal(t, wantProgramID, progID, "program ArtifactID mismatch for %q", raw)
					require.Equal(t, wantTestID, testID, "test ArtifactID mismatch for %q", raw)
				}
			}
		})
	}
}
