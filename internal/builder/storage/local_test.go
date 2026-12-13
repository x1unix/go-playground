package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
	"github.com/tevino/abool"
	"github.com/x1unix/go-playground/pkg/testutil"
	"go.uber.org/zap/zaptest"
)

func getTestDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp(os.TempDir(), "storage_test")
	require.NoError(t, err)
	return d
}

func TestBoundedBuffer(t *testing.T) {
	t.Run("exact limit preserved without truncation", func(t *testing.T) {
		buf := NewBoundedBuffer(DefaultMaxCompilerOutputSize)
		chunk := bytes.Repeat([]byte("a"), 1024)
		for i := 0; i < DefaultMaxCompilerOutputSize/1024; i++ {
			n, err := buf.Write(chunk)
			require.NoError(t, err)
			require.Equal(t, len(chunk), n)
		}

		require.False(t, buf.Truncated())
		got := buf.Bytes()
		require.Len(t, got, DefaultMaxCompilerOutputSize)
		require.NotContains(t, string(got), CompilerOutputTruncatedMarker)
	})

	t.Run("over limit multi-chunk drains and truncates within budget", func(t *testing.T) {
		buf := NewBoundedBuffer(DefaultMaxCompilerOutputSize)
		chunk := bytes.Repeat([]byte("b"), 4096)
		for i := 0; i < 40; i++ { // 160 KiB total
			n, err := buf.Write(chunk)
			require.NoError(t, err)
			require.Equal(t, len(chunk), n)
		}

		require.True(t, buf.Truncated())
		got := buf.String()
		require.LessOrEqual(t, len(got), DefaultMaxCompilerOutputSize)
		require.True(t, strings.HasSuffix(got, CompilerOutputTruncatedMarker))
		require.True(t, utf8.ValidString(got))
	})

	t.Run("over limit by one byte truncates within budget", func(t *testing.T) {
		buf := NewBoundedBuffer(DefaultMaxCompilerOutputSize)
		n, err := buf.Write(bytes.Repeat([]byte("c"), DefaultMaxCompilerOutputSize))
		require.NoError(t, err)
		require.Equal(t, DefaultMaxCompilerOutputSize, n)
		require.False(t, buf.Truncated())

		n, err = buf.Write([]byte("x"))
		require.NoError(t, err)
		require.Equal(t, 1, n)
		require.True(t, buf.Truncated())

		got := buf.String()
		require.Equal(t, DefaultMaxCompilerOutputSize, len(got))
		require.True(t, strings.HasSuffix(got, CompilerOutputTruncatedMarker))
	})

	t.Run("preserves valid utf-8 on truncation boundary", func(t *testing.T) {
		limit := len(CompilerOutputTruncatedMarker) + 5
		buf := NewBoundedBuffer(limit)
		// "ab" (2 bytes) + "🚀" (4 bytes) + "zz" -> prefixMax=5 splits "🚀" at byte 3
		_, err := buf.Write([]byte("ab🚀zz" + strings.Repeat("x", limit)))
		require.NoError(t, err)
		require.True(t, buf.Truncated())

		got := buf.String()
		require.LessOrEqual(t, len(got), limit)
		require.True(t, utf8.ValidString(got))
		require.Equal(t, "ab"+CompilerOutputTruncatedMarker, got)
	})
}

func TestLocalStorage_GetArtifact(t *testing.T) {
	r := require.New(t)
	testDir := getTestDir(t)
	defer os.RemoveAll(testDir)
	s, err := NewLocalStorage(zaptest.NewLogger(t), testDir)
	r.NoError(err, "failed to create test storage")
	r.Falsef(s.dirty.IsSet(), "dirty flag is not false")

	entries := map[string][]byte{
		"test1.go":   []byte("foo"),
		"foo/bar.go": []byte("bar"),
	}
	aid, err := GetArtifactID(entries)
	require.NoError(t, err, "failed to create a test artifact ID")

	// check not existing item
	_, err = s.GetArtifact(aid)
	r.EqualError(err, ErrNotExists.Error(), "got unexpected error type")

	// Start trash collector in background
	ctx, cancelFunc := context.WithCancel(context.Background())
	t.Cleanup(cancelFunc)

	// Create some data
	workspace, err := s.CreateWorkspace(aid, entries)
	require.NoError(t, err, "Workspace create error")
	strEndsWith(t, workspace.BinaryPath, ExtWasm)
	require.Len(t, workspace.Files, len(entries))

	for fileName, expectData := range entries {
		absPath := filepath.Join(workspace.WorkDir, fileName)
		require.Contains(t, workspace.Files, absPath, "missing file in workspace")
		gotData, err := os.ReadFile(absPath)

		require.NoError(t, err, "can't access expected file")
		require.Equalf(t, expectData, gotData, "file content mismatch: %q", absPath)
	}

	// Check storage dirty state
	r.True(s.dirty.IsSet(), "dirty flag should be true after file manipulation")

	binData := []byte("TEST")
	require.NoError(t, os.WriteFile(workspace.BinaryPath, binData, perm), "binary path not writable")
	require.NoError(t, s.SetArtifact(aid, &Artifact{
		CompilerOutput:    []byte("escape analysis\n"),
		HasCompilerOutput: true,
	}))

	// Try to get artifact from storage
	artifact, err := s.GetArtifact(aid)
	r.NoError(err, "failed to get saved artifact")
	defer artifact.Contents.Close()

	gotBinData, err := io.ReadAll(artifact.Contents)
	require.NoError(t, err, "can't read back bin data")
	r.Equal(binData, gotBinData, "bin data mismatch")
	r.Equal([]byte("escape analysis\n"), artifact.CompilerOutput, "compiler output mismatch")
	r.True(artifact.HasCompilerOutput)

	// Trash collector should clean all our garbage after some time
	require.NoError(t, s.Clean(ctx))
	r.False(s.dirty.IsSet(), "storage is still dirty after cleanup")
	_, err = s.GetArtifact(aid)
	r.Error(err, "test item was not removed after cleanup")
	r.EqualError(err, ErrNotExists.Error(), "should return ErrNotExists")
	cancelFunc()

	require.NoError(t, os.RemoveAll(testDir), "failed to remove test dir after exit")
}

func TestLocalStorage_SidecarAndBinaryOnlyReads(t *testing.T) {
	newFixture := func(t *testing.T) (*LocalStorage, ArtifactID, []byte) {
		t.Helper()
		s, err := NewLocalStorage(zaptest.NewLogger(t), t.TempDir())
		require.NoError(t, err)

		files := map[string][]byte{"main.go": []byte("package main\nfunc main() {}\n")}
		aid, err := GetArtifactID(files)
		require.NoError(t, err)

		ws, err := s.CreateWorkspace(aid, files)
		require.NoError(t, err)
		binData := []byte("wasm-binary")
		require.NoError(t, os.WriteFile(ws.BinaryPath, binData, perm))
		return s, aid, binData
	}

	t.Run("missing binary returns ErrNotExists and nil reader", func(t *testing.T) {
		s, err := NewLocalStorage(zaptest.NewLogger(t), t.TempDir())
		require.NoError(t, err)

		rc, err := s.GetArtifactBinary(ArtifactID("missing"))
		require.ErrorIs(t, err, ErrNotExists)
		require.Nil(t, rc)
	})

	t.Run("missing sidecar reports HasCompilerOutput false", func(t *testing.T) {
		s, aid, _ := newFixture(t)
		art, err := s.GetArtifact(aid)
		require.NoError(t, err)
		defer art.Contents.Close()
		require.False(t, art.HasCompilerOutput)
		require.Empty(t, art.CompilerOutput)
	})

	t.Run("silent build with HasCompilerOutput persists zero-byte sidecar", func(t *testing.T) {
		s, aid, _ := newFixture(t)
		require.NoError(t, s.SetArtifact(aid, &Artifact{HasCompilerOutput: true}))

		info, err := os.Stat(s.getCompilerOutputLocation(aid))
		require.NoError(t, err)
		require.Zero(t, info.Size())

		art, err := s.GetArtifact(aid)
		require.NoError(t, err)
		defer art.Contents.Close()
		require.True(t, art.HasCompilerOutput)
		require.Empty(t, art.CompilerOutput)
	})

	t.Run("exact-limit sidecar returned verbatim", func(t *testing.T) {
		s, aid, _ := newFixture(t)
		exact := bytes.Repeat([]byte("z"), DefaultMaxCompilerOutputSize)
		require.NoError(t, os.WriteFile(s.getCompilerOutputLocation(aid), exact, perm))

		art, err := s.GetArtifact(aid)
		require.NoError(t, err)
		defer art.Contents.Close()
		require.True(t, art.HasCompilerOutput)
		require.Equal(t, exact, art.CompilerOutput)
	})

	t.Run("pre-existing oversized sidecar is bounded and truncated within budget", func(t *testing.T) {
		s, aid, _ := newFixture(t)
		oversized := bytes.Repeat([]byte("q"), DefaultMaxCompilerOutputSize*3)
		require.NoError(t, os.WriteFile(s.getCompilerOutputLocation(aid), oversized, perm))

		art, err := s.GetArtifact(aid)
		require.NoError(t, err)
		defer art.Contents.Close()
		require.True(t, art.HasCompilerOutput)
		require.LessOrEqual(t, len(art.CompilerOutput), DefaultMaxCompilerOutputSize)
		require.True(t, strings.HasSuffix(string(art.CompilerOutput), CompilerOutputTruncatedMarker))
	})

	t.Run("GetArtifactBinary skips sidecar reads completely", func(t *testing.T) {
		s, aid, binData := newFixture(t)
		stderrPath := s.getCompilerOutputLocation(aid)
		// Replace .stderr with a directory so any attempt to read it fails.
		require.NoError(t, os.Mkdir(stderrPath, perm))
		defer os.RemoveAll(stderrPath)

		_, err := s.GetArtifact(aid)
		require.Error(t, err, "GetArtifact should fail when sidecar cannot be read")

		rc, err := s.GetArtifactBinary(aid)
		require.NoError(t, err, "GetArtifactBinary must not touch sidecar")
		defer rc.Close()

		got, err := io.ReadAll(rc)
		require.NoError(t, err)
		require.Equal(t, binData, got)
		require.Equal(t, int64(len(binData)), rc.Size())
	})

	t.Run("custom WithMaxCompilerOutputSize overrides default cap", func(t *testing.T) {
		const customLimit = 128
		s, err := NewLocalStorage(zaptest.NewLogger(t), t.TempDir(), WithMaxCompilerOutputSize(customLimit))
		require.NoError(t, err)

		files := map[string][]byte{"main.go": []byte("package main\nfunc main() {}\n")}
		aid, err := GetArtifactID(files)
		require.NoError(t, err)

		ws, err := s.CreateWorkspace(aid, files)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(ws.BinaryPath, []byte("wasm"), perm))

		require.NoError(t, s.SetArtifact(aid, &Artifact{
			CompilerOutput:    bytes.Repeat([]byte("m"), customLimit*2),
			HasCompilerOutput: true,
		}))

		art, err := s.GetArtifact(aid)
		require.NoError(t, err)
		defer art.Contents.Close()
		require.True(t, art.HasCompilerOutput)
		require.LessOrEqual(t, len(art.CompilerOutput), customLimit)
		require.True(t, strings.HasSuffix(string(art.CompilerOutput), CompilerOutputTruncatedMarker))
	})
}

func TestLocalStorage_SetArtifact_AtomicWrite(t *testing.T) {
	for _, tc := range []struct {
		name         string
		partialBytes int
	}{
		{name: "failed zero-byte write leaves no sidecar or temp file", partialBytes: 0},
		{name: "failed partial write leaves no sidecar or temp file", partialBytes: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := NewLocalStorage(zaptest.NewLogger(t), t.TempDir())
			require.NoError(t, err)

			files := map[string][]byte{"main.go": []byte("package main\nfunc main() {}\n")}
			aid, err := GetArtifactID(files)
			require.NoError(t, err)

			ws, err := s.CreateWorkspace(aid, files)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(ws.BinaryPath, []byte("wasm-binary"), perm))

			origWriter := writeTempFileContent
			t.Cleanup(func() { writeTempFileContent = origWriter })

			writeErr := errors.New("simulated write failure")
			writeTempFileContent = func(f *os.File, data []byte) error {
				if tc.partialBytes > 0 && len(data) >= tc.partialBytes {
					_, err := f.Write(data[:tc.partialBytes])
					require.NoError(t, err)
				}
				return writeErr
			}

			err = s.SetArtifact(aid, &Artifact{
				CompilerOutput:    []byte("expected diagnostics\n"),
				HasCompilerOutput: true,
			})
			require.ErrorIs(t, err, writeErr)

			_, statErr := os.Stat(s.getCompilerOutputLocation(aid))
			require.True(t, os.IsNotExist(statErr), "final sidecar must not exist after failed write")

			entries, err := os.ReadDir(s.binDir)
			require.NoError(t, err)
			for _, entry := range entries {
				require.NotContains(t, entry.Name(), ".tmp-", "temp file must be cleaned up on failure")
			}

			art, err := s.GetArtifact(aid)
			require.NoError(t, err)
			_ = art.Contents.Close()
			require.False(t, art.HasCompilerOutput)
			require.Empty(t, art.CompilerOutput)

			// Restoring normal writes succeeds cleanly.
			writeTempFileContent = origWriter
			require.NoError(t, s.SetArtifact(aid, &Artifact{
				CompilerOutput:    []byte("expected diagnostics\n"),
				HasCompilerOutput: true,
			}))

			art, err = s.GetArtifact(aid)
			require.NoError(t, err)
			_ = art.Contents.Close()
			require.True(t, art.HasCompilerOutput)
			require.Equal(t, []byte("expected diagnostics\n"), art.CompilerOutput)
		})
	}
}

func TestLocalStorage_clean(t *testing.T) {
	tempDir, err := os.MkdirTemp(os.TempDir(), "tempstore")
	require.NoError(t, err)
	defer os.RemoveAll(tempDir)

	cases := map[string]struct {
		dir     string
		store   *LocalStorage
		wantErr string
	}{
		"clean existing dir": {
			dir: tempDir,
		},
		"clean error": {
			store: &LocalStorage{
				log:     zaptest.NewLogger(t),
				workDir: "/a/b/c/d",
				useLock: &sync.Mutex{},
				dirty:   abool.NewBool(false),
				gcRun:   abool.NewBool(false),
				binDir:  filepath.Join("/dev", binDirName),
				srcDir:  filepath.Join("/dev", srcDirName),
			},
		},
	}

	for n, c := range cases {
		t.Run(n, func(t *testing.T) {
			if c.store == nil {
				store, err := NewLocalStorage(zaptest.NewLogger(t), c.dir)
				require.NoError(t, err)
				c.store = store
			}

			c.store.dirty.Set()
			err := c.store.clean()
			if c.wantErr != "" {
				testutil.ContainsError(t, err, c.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func strEndsWith(t *testing.T, str string, suffix string) {
	t.Helper()
	got := str[len(str)-len(suffix):]
	require.Equal(t, suffix, got)
}
