package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zaptest"

	"github.com/x1unix/go-playground/internal/builder"
	"github.com/x1unix/go-playground/internal/builder/storage"
)

type spyStore struct {
	t         *testing.T
	onGet     func(id storage.ArtifactID) (*storage.Artifact, error)
	getCalled bool
}

func (s *spyStore) GetArtifact(id storage.ArtifactID) (*storage.Artifact, error) {
	s.getCalled = true
	if s.onGet != nil {
		return s.onGet(id)
	}
	s.t.Fatalf("GetArtifact should not be called for invalid compilerOptions")
	return nil, storage.ErrNotExists
}

func (s *spyStore) GetArtifactBinary(id storage.ArtifactID) (storage.ReadCloseSizer, error) {
	s.t.Fatalf("GetArtifactBinary should not be called during compile")
	return nil, storage.ErrNotExists
}

func (s *spyStore) SetArtifact(id storage.ArtifactID, e *storage.Artifact) error {
	s.t.Fatalf("SetArtifact should not be called for invalid compilerOptions")
	return nil
}

func (s *spyStore) CreateWorkspace(id storage.ArtifactID, files map[string][]byte) (*storage.Workspace, error) {
	s.t.Fatalf("CreateWorkspace should not be called for invalid compilerOptions")
	return nil, nil
}

func (s *spyStore) Clean(ctx context.Context) error {
	return nil
}

type noopReadCloseSizer struct {
	strings.Reader
}

func (n *noopReadCloseSizer) Close() error { return nil }

func TestAPIv2Handler_HandleCompile_RejectsInvalidCompilerOptionsBeforeBuilder(t *testing.T) {
	cases := map[string]string{
		"mixed valid and invalid outer":    "-trimpath -toolexec=/tmp/evil",
		"mixed valid and invalid gcflags":  `-gcflags='-N -B'`,
		"duplicate outer flag":             "-trimpath -trimpath",
		"duplicate outer gcflags":          "-gcflags=-N -gcflags=-l",
		"repeated inner -m":                `-gcflags='-m -m'`,
		"conflicting inner -m=1 -m=2":      `-gcflags='-m=1 -m=2'`,
		"empty tag segment":                "-tags=a,,b",
		"raw byte length over 512 spaces":  strings.Repeat(" ", 513),
		"control char before trim":         "\n-trimpath",
		"nul byte before trim":             "  \x00  ",
		"nested inner token limit":         "-gcflags='" + strings.TrimSpace(strings.Repeat("-N ", 17)) + "'",
		"outer @-prefixed token":           "@args.txt",
		"gcflags @-prefixed token":         "-gcflags=@args.txt",
		"ldflags @-prefixed token":         "-ldflags=@args.txt",
		"package pattern in gcflags":       `-gcflags='all=-N -l'`,
		"package pattern in ldflags":       `-ldflags='all=-s -w'`,
		"disallowed -asmflags":             `-asmflags='-trimpath'`,
		"external linker -linkmode":        `-ldflags='-linkmode=external'`,
		"external linker --linkmode":       `-ldflags='--linkmode=external'`,
		"external linker -extld":           `-ldflags='-extld=/bin/sh'`,
		"external linker -extldflags":      `-ldflags='-extldflags=-Wl,--version'`,
		"linker -asan":                     `-ldflags='-asan'`,
		"linker -msan":                     `-ldflags='-msan'`,
		"gcflags -o override":              `-gcflags='-o /tmp/pwn'`,
		"ldflags -o override":              `-ldflags='-o /tmp/pwn'`,
		"gcflags -cpuprofile":              `-gcflags='-cpuprofile=/tmp/p'`,
		"ldflags -memprofile":              `-ldflags='-memprofile=/tmp/p'`,
		"gcflags -importcfg":               `-gcflags='-importcfg=/etc/passwd'`,
		"gcflags -embedcfg":                `-gcflags='-embedcfg=/etc/passwd'`,
		"gcflags -coveragecfg":             `-gcflags='-coveragecfg=/etc/passwd'`,
		"ldflags -importcfg":               `-ldflags='-importcfg=/etc/passwd'`,
	}

	for name, rawOpts := range cases {
		t.Run(name, func(t *testing.T) {
			store := &spyStore{t: t}
			svc := builder.NewBuildService(zaptest.NewLogger(t), builder.BuildEnvironmentConfig{}, store)
			handler := NewAPIv2Handler(APIv2HandlerConfig{Builder: svc})
			router := mux.NewRouter()
			handler.Mount(router)

			body, err := json.Marshal(FilesPayload{
				Files: map[string]string{
					"main.go": "package main\nfunc main() {}\n",
				},
				CompilerOptions: rawOpts,
			})
			require.NoError(t, err)

			req := httptest.NewRequest(http.MethodPost, "/compile", bytes.NewReader(body))
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			require.Equal(t, http.StatusBadRequest, rec.Code, "body: %s", rec.Body.String())
			require.False(t, store.getCalled, "cache lookup must not run for invalid compilerOptions")

			var errResp ErrorResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &errResp))
			require.NotEmpty(t, errResp.Error)
		})
	}
}

func TestAPIv2Handler_HandleCompile_CanonicalizesValidCompilerOptions(t *testing.T) {
	files := map[string][]byte{
		"main.go": []byte("package main\nfunc main() {}\n"),
		"go.mod":  []byte("module app\n"),
	}
	wantID, err := storage.GetArtifactID(files, "-gcflags=-N -l", "-trimpath")
	require.NoError(t, err)

	store := &spyStore{
		t: t,
		onGet: func(id storage.ArtifactID) (*storage.Artifact, error) {
			require.Equal(t, wantID, id)
			return &storage.Artifact{
				Contents:          &noopReadCloseSizer{},
				CompilerOutput:    []byte("cached ok\n"),
				HasCompilerOutput: true,
			}, nil
		},
	}
	svc := builder.NewBuildService(zaptest.NewLogger(t), builder.BuildEnvironmentConfig{}, store)
	handler := NewAPIv2Handler(APIv2HandlerConfig{Builder: svc})
	router := mux.NewRouter()
	handler.Mount(router)

	body, err := json.Marshal(FilesPayload{
		Files: map[string]string{
			"main.go": string(files["main.go"]),
			"go.mod":  string(files["go.mod"]),
		},
		CompilerOptions: `-trimpath -gcflags "-l -N"`,
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/compile", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	require.True(t, store.getCalled)

	var resp BuildResponseV2
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, wantID.Ext(storage.ExtWasm), resp.FileName)
	require.Equal(t, "cached ok\n", resp.CompilerOutput)
}
