package builder

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/x1unix/go-playground/internal/builder/storage"
	"github.com/x1unix/go-playground/pkg/testutil"
	"github.com/x1unix/go-playground/pkg/util/osutil"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap/zaptest"
)

type testReadCloser struct {
	strings.Reader
}

func (ts *testReadCloser) Close() error {
	return nil
}

type testStorage struct {
	getArtifact       func(id storage.ArtifactID) (*storage.Artifact, error)
	getArtifactBinary func(id storage.ArtifactID) (storage.ReadCloseSizer, error)
	setArtifact       func(id storage.ArtifactID, e *storage.Artifact) error
	createWorkspace   func(id storage.ArtifactID, entries map[string][]byte) (*storage.Workspace, error)
	clean             func(ctx context.Context) error
}

func (ts testStorage) GetArtifact(id storage.ArtifactID) (*storage.Artifact, error) {
	if ts.getArtifact != nil {
		return ts.getArtifact(id)
	}
	return nil, storage.ErrNotExists
}

func (ts testStorage) GetArtifactBinary(id storage.ArtifactID) (storage.ReadCloseSizer, error) {
	if ts.getArtifactBinary != nil {
		return ts.getArtifactBinary(id)
	}
	return nil, storage.ErrNotExists
}

func (ts testStorage) SetArtifact(id storage.ArtifactID, e *storage.Artifact) error {
	if ts.setArtifact != nil {
		return ts.setArtifact(id, e)
	}
	return nil
}

func (ts testStorage) CreateWorkspace(id storage.ArtifactID, entries map[string][]byte) (*storage.Workspace, error) {
	return ts.createWorkspace(id, entries)
}

func (ts testStorage) Clean(ctx context.Context) error {
	if ts.clean != nil {
		return ts.clean(ctx)
	}

	return errors.New("not implemented")
}

func TestBuildService_GetArtifact(t *testing.T) {
	cases := map[string]struct {
		artifactID storage.ArtifactID
		wantErr    string
		beforeRun  func(t *testing.T) storage.StoreProvider
	}{
		"works without reading sidecar": {
			artifactID: "test",
			beforeRun: func(t *testing.T) storage.StoreProvider {
				return testStorage{
					getArtifact: func(id storage.ArtifactID) (*storage.Artifact, error) {
						t.Fatalf("GetArtifact should not be called for binary-only download")
						return nil, nil
					},
					getArtifactBinary: func(id storage.ArtifactID) (storage.ReadCloseSizer, error) {
						require.Equal(t, "test", string(id))
						return &testReadCloser{}, nil
					},
				}
			},
		},
		"handle error": {
			artifactID: "foobar",
			wantErr:    "test error",
			beforeRun: func(t *testing.T) storage.StoreProvider {
				return testStorage{
					getArtifactBinary: func(id storage.ArtifactID) (storage.ReadCloseSizer, error) {
						require.Equal(t, "foobar", string(id))
						return nil, errors.New("test error")
					},
				}
			},
		},
	}

	for k, v := range cases {
		t.Run(k, func(t *testing.T) {
			ts := v.beforeRun(t)
			bs := NewBuildService(zaptest.NewLogger(t), BuildEnvironmentConfig{}, ts)
			got, err := bs.GetArtifact(v.artifactID)
			if v.wantErr != "" {
				require.Error(t, err)
				require.EqualError(t, err, v.wantErr)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, got)
		})
	}
}

func TestBuildService_GetArtifact_DoesNotReadStderrSidecar(t *testing.T) {
	tempDir := t.TempDir()
	store, err := storage.NewLocalStorage(zaptest.NewLogger(t), tempDir)
	require.NoError(t, err)

	files := map[string][]byte{"main.go": []byte("package main\nfunc main() {}\n")}
	aid, err := storage.GetArtifactID(files)
	require.NoError(t, err)

	ws, err := store.CreateWorkspace(aid, files)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(ws.BinaryPath, []byte("wasm-bytes"), 0744))

	// Put a directory at the .stderr sidecar path so reading it fails.
	stderrPath := filepath.Join(filepath.Dir(ws.BinaryPath), aid.Ext("stderr"))
	require.NoError(t, os.Mkdir(stderrPath, 0744))

	bs := NewBuildService(zaptest.NewLogger(t), BuildEnvironmentConfig{}, store)
	rc, err := bs.GetArtifact(aid)
	require.NoError(t, err)
	defer rc.Close()

	got, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.Equal(t, []byte("wasm-bytes"), got)
}

func TestBuildService_Build(t *testing.T) {
	tempDir, err := os.MkdirTemp(os.TempDir(), "tempstore")
	require.NoError(t, err)
	defer os.RemoveAll(tempDir)
	cases := map[string]struct {
		skip         bool
		files        map[string][]byte
		options      BuildOptions
		cmdRunner    func(t *testing.T, ctrl *gomock.Controller) CommandRunner
		wantErr      string
		wantResult   func(files map[string][]byte, options BuildOptions) *Result
		beforeRun    func(t *testing.T)
		onErrorCheck func(t *testing.T, err error)
		store        func(t *testing.T, files map[string][]byte) (storage.StoreProvider, func() error)
	}{
		"bad store": {
			wantErr: "test error",
			files: map[string][]byte{
				"foo.go": []byte("test"),
			},
			store: func(t *testing.T, files map[string][]byte) (storage.StoreProvider, func() error) {
				return testStorage{
					getArtifact: func(id storage.ArtifactID) (*storage.Artifact, error) {
						return nil, errors.New("test error")
					},
				}, nil
			},
		},
		"cached build": {
			files: map[string][]byte{
				"file.go": []byte("test"),
			},
			wantResult: func(files map[string][]byte, _ BuildOptions) *Result {
				return &Result{
					FileName: mustArtifactID(t, files, BuildOptions{}).String() + ".wasm",
				}
			},
			store: func(t *testing.T, files map[string][]byte) (storage.StoreProvider, func() error) {
				return testStorage{
					getArtifact: func(id storage.ArtifactID) (*storage.Artifact, error) {
						w := mustArtifactID(t, files, BuildOptions{})
						require.Equal(t, w, id)
						return &storage.Artifact{Contents: &testReadCloser{}}, nil
					},
				}, nil
			},
		},
		"new build": {
			wantErr: "can't load package",
			files: map[string][]byte{
				"foo.go": []byte("test"),
			},
			store: func(t *testing.T, files map[string][]byte) (storage.StoreProvider, func() error) {
				s, err := storage.NewLocalStorage(zaptest.NewLogger(t), tempDir)
				require.NoError(t, err)
				return s, func() error {
					return os.RemoveAll(tempDir)
				}
			},
			onErrorCheck: func(t *testing.T, err error) {
				_, ok := err.(*BuildError)
				require.True(t, ok, "expected compiler error")
			},
		},
		"program build exposes compiler output": {
			files: map[string][]byte{
				"main.go": []byte("package main\nfunc main() {}\n"),
				"go.mod":  []byte("module foo"),
			},
			options: BuildOptions{
				CompilerOptions: []string{"-gcflags=-N -l", "-trimpath"},
			},
			store: func(t *testing.T, _ map[string][]byte) (storage.StoreProvider, func() error) {
				return testStorage{
					setArtifact: func(id storage.ArtifactID, e *storage.Artifact) error {
						require.Equal(t, "compiler diagnostics\n", string(e.CompilerOutput))
						require.True(t, e.HasCompilerOutput)
						return nil
					},
					createWorkspace: func(id storage.ArtifactID, entries map[string][]byte) (*storage.Workspace, error) {
						return &storage.Workspace{
							WorkDir:    "/tmp",
							BinaryPath: "test.wasm",
							Files:      nil,
						}, nil
					},
				}, nil
			},
			cmdRunner: func(t *testing.T, ctrl *gomock.Controller) CommandRunner {
				m := NewMockCommandRunner(ctrl)
				// Assert go mod tidy never receives user compiler options.
				m.EXPECT().RunCommand(testutil.MatchCommand("go", "mod", "tidy")).Return(nil)
				m.EXPECT().
					RunCommand(testutil.MatchCommand("go", "build", "-gcflags=-N -l", "-trimpath", "-o", "test.wasm", ".")).
					DoAndReturn(func(cmd *exec.Cmd) error {
						_, err := io.WriteString(cmd.Stderr, "compiler diagnostics\n")
						return err
					})
				return m
			},
			wantResult: func(files map[string][]byte, options BuildOptions) *Result {
				return &Result{
					FileName:       mustArtifactID(t, files, options).String() + ".wasm",
					CompilerOutput: "compiler diagnostics\n",
				}
			},
		},
		"compiler options use cache when available": {
			files: map[string][]byte{
				"main.go": []byte("package main\nfunc main() {}\n"),
				"go.mod":  []byte("module foo"),
			},
			options: BuildOptions{
				CompilerOptions: []string{"-gcflags=-m"},
			},
			store: func(t *testing.T, files map[string][]byte) (storage.StoreProvider, func() error) {
				return testStorage{
					getArtifact: func(id storage.ArtifactID) (*storage.Artifact, error) {
						w := mustArtifactID(t, files, BuildOptions{
							CompilerOptions: []string{"-gcflags=-m"},
						})
						require.Equal(t, w, id)
						return &storage.Artifact{
							Contents:          &testReadCloser{},
							CompilerOutput:    []byte("escape analysis\n"),
							HasCompilerOutput: true,
						}, nil
					},
				}, nil
			},
			cmdRunner: func(t *testing.T, ctrl *gomock.Controller) CommandRunner {
				return NewMockCommandRunner(ctrl)
			},
			wantResult: func(files map[string][]byte, options BuildOptions) *Result {
				return &Result{
					FileName:       mustArtifactID(t, files, options).String() + ".wasm",
					CompilerOutput: "escape analysis\n",
				}
			},
		},
		"compiler options rebuild cached artifact when compiler output sidecar is missing": {
			files: map[string][]byte{
				"main.go": []byte("package main\nfunc main() {}\n"),
				"go.mod":  []byte("module foo"),
			},
			options: BuildOptions{
				CompilerOptions: []string{"-gcflags=-m"},
			},
			store: func(t *testing.T, files map[string][]byte) (storage.StoreProvider, func() error) {
				return testStorage{
					getArtifact: func(id storage.ArtifactID) (*storage.Artifact, error) {
						w := mustArtifactID(t, files, BuildOptions{
							CompilerOptions: []string{"-gcflags=-m"},
						})
						require.Equal(t, w, id)
						return &storage.Artifact{
							Contents:          &testReadCloser{},
							HasCompilerOutput: false,
						}, nil
					},
					setArtifact: func(id storage.ArtifactID, e *storage.Artifact) error {
						require.Equal(t, "escape analysis\n", string(e.CompilerOutput))
						require.True(t, e.HasCompilerOutput)
						return nil
					},
					createWorkspace: func(id storage.ArtifactID, entries map[string][]byte) (*storage.Workspace, error) {
						return &storage.Workspace{
							WorkDir:    "/tmp",
							BinaryPath: "test.wasm",
							Files:      nil,
						}, nil
					},
				}, nil
			},
			cmdRunner: func(t *testing.T, ctrl *gomock.Controller) CommandRunner {
				m := NewMockCommandRunner(ctrl)
				m.EXPECT().RunCommand(testutil.MatchCommand("go", "mod", "tidy")).Return(nil)
				m.EXPECT().
					RunCommand(testutil.MatchCommand("go", "build", "-gcflags=-m", "-o", "test.wasm", ".")).
					DoAndReturn(func(cmd *exec.Cmd) error {
						_, err := io.WriteString(cmd.Stderr, "escape analysis\n")
						return err
					})
				return m
			},
			wantResult: func(files map[string][]byte, options BuildOptions) *Result {
				return &Result{
					FileName:       mustArtifactID(t, files, options).String() + ".wasm",
					CompilerOutput: "escape analysis\n",
				}
			},
		},
		"bad environment": {
			wantErr: `executable file not found`,
			files: map[string][]byte{
				"foo.go": []byte("test"),
			},
			store: func(t *testing.T, files map[string][]byte) (storage.StoreProvider, func() error) {
				t.Setenv("PATH", ".")
				s, err := storage.NewLocalStorage(zaptest.NewLogger(t), tempDir)
				require.NoError(t, err)
				return s, func() error {
					return os.RemoveAll(tempDir)
				}
			},
		},
		"empty project": {
			wantErr: "no buildable Go source files",
			store: func(t *testing.T, _ map[string][]byte) (storage.StoreProvider, func() error) {
				return nil, nil
			},
		},
		"too many files": {
			wantErr: "too many files",
			files: map[string][]byte{
				"0":  nil,
				"1":  nil,
				"2":  nil,
				"3":  nil,
				"4":  nil,
				"5":  nil,
				"6":  nil,
				"7":  nil,
				"8":  nil,
				"9":  nil,
				"10": nil,
				"11": nil,
				"12": nil,
			},
			store: func(t *testing.T, _ map[string][]byte) (storage.StoreProvider, func() error) {
				return nil, nil
			},
		},
		"path too deep": {
			wantErr: "file path is too deep",
			files: map[string][]byte{
				"a/b/c/d/e/f/g/h/i.go": []byte("package main"),
			},
			store: func(t *testing.T, _ map[string][]byte) (storage.StoreProvider, func() error) {
				return nil, nil
			},
		},
		"empty file": {
			wantErr: "file main.go is empty",
			files: map[string][]byte{
				"main.go": []byte("  "),
			},
			store: func(t *testing.T, _ map[string][]byte) (storage.StoreProvider, func() error) {
				return nil, nil
			},
		},
		"bad path": {
			wantErr: "invalid file name",
			files: map[string][]byte{
				"../main.go": []byte("a"),
			},
			store: func(t *testing.T, _ map[string][]byte) (storage.StoreProvider, func() error) {
				return nil, nil
			},
		},
		"non go files": {
			wantErr: "invalid file name",
			files: map[string][]byte{
				"text.png": []byte("a"),
			},
			store: func(t *testing.T, _ map[string][]byte) (storage.StoreProvider, func() error) {
				return nil, nil
			},
		},
		"handle no space left": {
			wantErr: "no space left",
			files: map[string][]byte{
				"main.go": []byte("package main"),
			},
			store: func(t *testing.T, _ map[string][]byte) (storage.StoreProvider, func() error) {
				return testStorage{
					createWorkspace: func(id storage.ArtifactID, entries map[string][]byte) (*storage.Workspace, error) {
						return nil, &os.PathError{Err: syscall.ENOSPC, Op: "write"}
					},
					clean: func(_ context.Context) error {
						t.Log("cleanup called")
						return nil
					},
				}, nil
			},
			cmdRunner: func(t *testing.T, ctrl *gomock.Controller) CommandRunner {
				m := NewMockCommandRunner(ctrl)
				m.EXPECT().RunCommand(testutil.MatchCommand("go", "clean", "-modcache", "-cache", "-testcache", "-fuzzcache")).Return(nil)
				return m
			},
		},
		"unit test build with compiler options isolates go mod tidy": {
			files: map[string][]byte{
				"main_test.go": []byte("package main"),
				"go.mod":       []byte("module foo"),
			},
			options: BuildOptions{
				CompilerOptions: []string{"-gcflags=-N -l", "-trimpath"},
			},
			store: func(t *testing.T, _ map[string][]byte) (storage.StoreProvider, func() error) {
				return testStorage{
					createWorkspace: func(id storage.ArtifactID, entries map[string][]byte) (*storage.Workspace, error) {
						return &storage.Workspace{
							WorkDir:    "/tmp",
							BinaryPath: "test.wasm",
							Files:      nil,
						}, nil
					},
					clean: func(_ context.Context) error {
						t.Log("cleanup called")
						return nil
					},
				}, nil
			},
			cmdRunner: func(t *testing.T, ctrl *gomock.Controller) CommandRunner {
				m := NewMockCommandRunner(ctrl)
				m.EXPECT().RunCommand(testutil.MatchCommand("go", "mod", "tidy")).Return(nil)
				m.EXPECT().RunCommand(testutil.MatchCommand("go", "test", "-gcflags=-N -l", "-trimpath", "-c", "-o", "test.wasm")).Return(nil)
				return m
			},
			wantResult: func(files map[string][]byte, opts BuildOptions) *Result {
				return &Result{
					FileName: mustArtifactID(t, files, opts).String() + ".wasm",
					IsTest:   true,
				}
			},
		},
		"benchmark and fuzzing": {
			files: map[string][]byte{
				"bench_test.go": []byte("package main\nfunc BenchmarkFoo(b *testing.B) {\n}"),
				"fuzz_test.go":  []byte("package main\nfunc FuzzFoo(b *testing.F) {\n}"),
				"go.mod":        []byte("module foo"),
			},
			store: func(t *testing.T, _ map[string][]byte) (storage.StoreProvider, func() error) {
				return testStorage{
					createWorkspace: func(id storage.ArtifactID, entries map[string][]byte) (*storage.Workspace, error) {
						return &storage.Workspace{
							WorkDir:    "/tmp",
							BinaryPath: "test.wasm",
							Files:      nil,
						}, nil
					},
					clean: func(_ context.Context) error {
						t.Log("cleanup called")
						return nil
					},
				}, nil
			},
			cmdRunner: func(t *testing.T, ctrl *gomock.Controller) CommandRunner {
				m := NewMockCommandRunner(ctrl)
				m.EXPECT().RunCommand(testutil.MatchCommand("go", "mod", "tidy")).Return(nil)
				m.EXPECT().RunCommand(testutil.MatchCommand("go", "test", "-bench=.", "-fuzz=.", "-c", "-o", "test.wasm")).Return(nil)
				return m
			},
			wantResult: func(files map[string][]byte, _ BuildOptions) *Result {
				return &Result{
					FileName:     mustArtifactID(t, files, BuildOptions{}).String() + ".wasm",
					IsTest:       true,
					HasBenchmark: true,
					HasFuzz:      true,
				}
			},
		},
	}

	for n, c := range cases {
		if c.skip {
			continue
		}
		t.Run(n, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			if c.beforeRun != nil {
				c.beforeRun(t)
			}

			store, cancel := c.store(t, c.files)
			if cancel != nil {
				defer func() {
					if err := cancel(); err != nil {
						t.Logf("Warning: %s", err)
						return
					}
					t.Log("defer success")
				}()
			}

			bs := NewBuildService(zaptest.NewLogger(t), BuildEnvironmentConfig{}, store)
			if c.cmdRunner != nil {
				bs.cmdRunner = c.cmdRunner(t, ctrl)
			}

			got, err := bs.Build(context.TODO(), c.files, c.options)
			if c.wantErr != "" {
				if c.onErrorCheck != nil {
					c.onErrorCheck(t, err)
					return
				}
				testutil.ContainsError(t, err, c.wantErr)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, got)
			require.Equal(t, c.wantResult(c.files, c.options), got)
		})
	}
}

func TestBuildService_BoundedCompilerOutput(t *testing.T) {
	files := map[string][]byte{
		"main.go": []byte("package main\nfunc main() {}\n"),
		"go.mod":  []byte("module foo"),
	}

	t.Run("exact limit on success preserved verbatim", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		var stored []byte
		store := testStorage{
			createWorkspace: func(id storage.ArtifactID, entries map[string][]byte) (*storage.Workspace, error) {
				return &storage.Workspace{WorkDir: "/tmp", BinaryPath: "test.wasm"}, nil
			},
			setArtifact: func(id storage.ArtifactID, e *storage.Artifact) error {
				stored = e.CompilerOutput
				return nil
			},
		}

		m := NewMockCommandRunner(ctrl)
		m.EXPECT().RunCommand(testutil.MatchCommand("go", "mod", "tidy")).Return(nil)
		m.EXPECT().RunCommand(testutil.MatchCommand("go", "build", "-gcflags=-m", "-o", "test.wasm", ".")).
			DoAndReturn(func(cmd *exec.Cmd) error {
				chunk := bytes.Repeat([]byte("a"), 1024)
				for i := 0; i < storage.DefaultMaxCompilerOutputSize/1024; i++ {
					_, err := cmd.Stderr.Write(chunk)
					require.NoError(t, err)
				}
				return nil
			})

		bs := NewBuildService(zaptest.NewLogger(t), BuildEnvironmentConfig{}, store)
		bs.cmdRunner = m

		res, err := bs.Build(context.Background(), files, BuildOptions{CompilerOptions: []string{"-gcflags=-m"}})
		require.NoError(t, err)
		require.Len(t, res.CompilerOutput, storage.DefaultMaxCompilerOutputSize)
		require.NotContains(t, res.CompilerOutput, storage.CompilerOutputTruncatedMarker)
		require.Equal(t, res.CompilerOutput, string(stored))
	})

	t.Run("over limit multi-chunk on success is capped within budget", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		var stored []byte
		store := testStorage{
			createWorkspace: func(id storage.ArtifactID, entries map[string][]byte) (*storage.Workspace, error) {
				return &storage.Workspace{WorkDir: "/tmp", BinaryPath: "test.wasm"}, nil
			},
			setArtifact: func(id storage.ArtifactID, e *storage.Artifact) error {
				stored = e.CompilerOutput
				return nil
			},
		}

		m := NewMockCommandRunner(ctrl)
		m.EXPECT().RunCommand(testutil.MatchCommand("go", "mod", "tidy")).Return(nil)
		m.EXPECT().RunCommand(testutil.MatchCommand("go", "build", "-gcflags=-m", "-o", "test.wasm", ".")).
			DoAndReturn(func(cmd *exec.Cmd) error {
				chunk := bytes.Repeat([]byte("b"), 4096)
				for i := 0; i < 32; i++ { // 128 KiB
					n, err := cmd.Stderr.Write(chunk)
					require.NoError(t, err)
					require.Equal(t, len(chunk), n)
				}
				return nil
			})

		bs := NewBuildService(zaptest.NewLogger(t), BuildEnvironmentConfig{}, store)
		bs.cmdRunner = m

		res, err := bs.Build(context.Background(), files, BuildOptions{CompilerOptions: []string{"-gcflags=-m"}})
		require.NoError(t, err)
		require.LessOrEqual(t, len(res.CompilerOutput), storage.DefaultMaxCompilerOutputSize)
		require.True(t, strings.HasSuffix(res.CompilerOutput, storage.CompilerOutputTruncatedMarker))
		require.Equal(t, res.CompilerOutput, string(stored))
	})

	t.Run("exact limit on build failure preserved verbatim", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		store := testStorage{
			createWorkspace: func(id storage.ArtifactID, entries map[string][]byte) (*storage.Workspace, error) {
				return &storage.Workspace{WorkDir: "/tmp", BinaryPath: "test.wasm"}, nil
			},
		}

		m := NewMockCommandRunner(ctrl)
		m.EXPECT().RunCommand(testutil.MatchCommand("go", "mod", "tidy")).Return(nil)
		m.EXPECT().RunCommand(testutil.MatchCommand("go", "build", "-o", "test.wasm", ".")).
			DoAndReturn(func(cmd *exec.Cmd) error {
				chunk := bytes.Repeat([]byte("e"), 1024)
				for i := 0; i < storage.DefaultMaxCompilerOutputSize/1024; i++ {
					_, err := cmd.Stderr.Write(chunk)
					require.NoError(t, err)
				}
				return errors.New("exit status 1")
			})

		bs := NewBuildService(zaptest.NewLogger(t), BuildEnvironmentConfig{}, store)
		bs.cmdRunner = m

		_, err := bs.Build(context.Background(), files, BuildOptions{})
		require.Error(t, err)
		require.True(t, IsBuildError(err))
		require.Len(t, err.Error(), storage.DefaultMaxCompilerOutputSize)
		require.NotContains(t, err.Error(), storage.CompilerOutputTruncatedMarker)
	})

	t.Run("over limit multi-chunk on build failure is capped within budget", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		store := testStorage{
			createWorkspace: func(id storage.ArtifactID, entries map[string][]byte) (*storage.Workspace, error) {
				return &storage.Workspace{WorkDir: "/tmp", BinaryPath: "test.wasm"}, nil
			},
		}

		m := NewMockCommandRunner(ctrl)
		m.EXPECT().RunCommand(testutil.MatchCommand("go", "mod", "tidy")).Return(nil)
		m.EXPECT().RunCommand(testutil.MatchCommand("go", "build", "-o", "test.wasm", ".")).
			DoAndReturn(func(cmd *exec.Cmd) error {
				chunk := bytes.Repeat([]byte("f"), 4096)
				for i := 0; i < 32; i++ {
					n, err := cmd.Stderr.Write(chunk)
					require.NoError(t, err)
					require.Equal(t, len(chunk), n)
				}
				return errors.New("exit status 1")
			})

		bs := NewBuildService(zaptest.NewLogger(t), BuildEnvironmentConfig{}, store)
		bs.cmdRunner = m

		_, err := bs.Build(context.Background(), files, BuildOptions{})
		require.Error(t, err)
		require.True(t, IsBuildError(err))
		require.LessOrEqual(t, len(err.Error()), storage.DefaultMaxCompilerOutputSize)
		require.True(t, strings.HasSuffix(err.Error(), storage.CompilerOutputTruncatedMarker))
	})

	t.Run("custom MaxCompilerOutputSize overrides default cap", func(t *testing.T) {
		const customLimit = 128
		ctrl := gomock.NewController(t)
		store := testStorage{
			createWorkspace: func(id storage.ArtifactID, entries map[string][]byte) (*storage.Workspace, error) {
				return &storage.Workspace{WorkDir: "/tmp", BinaryPath: "test.wasm"}, nil
			},
		}
		m := NewMockCommandRunner(ctrl)
		m.EXPECT().RunCommand(testutil.MatchCommand("go", "mod", "tidy")).Return(nil)
		m.EXPECT().
			RunCommand(testutil.MatchCommand("go", "build", "-o", "test.wasm", ".")).
			DoAndReturn(func(cmd *exec.Cmd) error {
				_, err := cmd.Stderr.Write(bytes.Repeat([]byte("z"), customLimit*3))
				return err
			})

		bs := NewBuildService(zaptest.NewLogger(t), BuildEnvironmentConfig{MaxCompilerOutputSize: customLimit}, store)
		bs.cmdRunner = m

		res, err := bs.Build(context.Background(), files, BuildOptions{})
		require.NoError(t, err)
		require.LessOrEqual(t, len(res.CompilerOutput), customLimit)
		require.True(t, strings.HasSuffix(res.CompilerOutput, storage.CompilerOutputTruncatedMarker))
	})
}

func TestBuildService_CacheScenarios(t *testing.T) {
	newFiles := func() map[string][]byte {
		return map[string][]byte{
			"main.go": []byte("package main\nfunc main() {}\n"),
			"go.mod":  []byte("module foo\n"),
		}
	}

	writeBinaryOnBuild := func(stderr string) func(cmd *exec.Cmd) error {
		return func(cmd *exec.Cmd) error {
			for i := 0; i < len(cmd.Args)-1; i++ {
				if cmd.Args[i] == "-o" {
					if err := os.WriteFile(cmd.Args[i+1], []byte("wasm"), 0744); err != nil {
						return err
					}
					break
				}
			}
			if stderr != "" {
				_, err := io.WriteString(cmd.Stderr, stderr)
				return err
			}
			return nil
		}
	}

	t.Run("1. no options silent hits cache on second call", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		store, err := storage.NewLocalStorage(zaptest.NewLogger(t), t.TempDir())
		require.NoError(t, err)

		m := NewMockCommandRunner(ctrl)
		m.EXPECT().RunCommand(testutil.MatchCommand("go", "mod", "tidy")).Times(1).Return(nil)
		m.EXPECT().RunCommand(gomock.Any()).Times(1).DoAndReturn(writeBinaryOnBuild(""))

		bs := NewBuildService(zaptest.NewLogger(t), BuildEnvironmentConfig{}, store)
		bs.cmdRunner = m

		res1, err := bs.Build(context.Background(), newFiles(), BuildOptions{})
		require.NoError(t, err)
		require.Empty(t, res1.CompilerOutput)

		res2, err := bs.Build(context.Background(), newFiles(), BuildOptions{})
		require.NoError(t, err)
		require.Equal(t, res1, res2)
	})

	t.Run("2. silent options (-trimpath / -ldflags='-s -w') write 0-byte sidecar and hit cache on second call", func(t *testing.T) {
		for _, rawOpts := range []string{"-trimpath", `-ldflags='-s -w'`} {
			t.Run(rawOpts, func(t *testing.T) {
				ctrl := gomock.NewController(t)
				baseDir := t.TempDir()
				store, err := storage.NewLocalStorage(zaptest.NewLogger(t), baseDir)
				require.NoError(t, err)

				parsed, err := ParseCompilerOptions(rawOpts)
				require.NoError(t, err)

				m := NewMockCommandRunner(ctrl)
				m.EXPECT().RunCommand(testutil.MatchCommand("go", "mod", "tidy")).Times(1).Return(nil)
				m.EXPECT().RunCommand(gomock.Any()).Times(1).DoAndReturn(writeBinaryOnBuild(""))

				bs := NewBuildService(zaptest.NewLogger(t), BuildEnvironmentConfig{}, store)
				bs.cmdRunner = m

				res1, err := bs.Build(context.Background(), newFiles(), BuildOptions{CompilerOptions: parsed})
				require.NoError(t, err)
				require.Empty(t, res1.CompilerOutput)

				aid, err := storage.GetArtifactID(newFiles(), parsed...)
				require.NoError(t, err)
				sidecarPath := filepath.Join(baseDir, "goplay-builds", "bin", aid.Ext("stderr"))
				info, err := os.Stat(sidecarPath)
				require.NoError(t, err)
				require.Zero(t, info.Size())

				// Second call must hit cache without running any commands.
				res2, err := bs.Build(context.Background(), newFiles(), BuildOptions{CompilerOptions: parsed})
				require.NoError(t, err)
				require.Equal(t, res1, res2)
			})
		}
	})

	t.Run("3. diagnostics present returns cached diagnostics on second call", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		store, err := storage.NewLocalStorage(zaptest.NewLogger(t), t.TempDir())
		require.NoError(t, err)

		opts, err := ParseCompilerOptions("-gcflags='-m'")
		require.NoError(t, err)

		m := NewMockCommandRunner(ctrl)
		m.EXPECT().RunCommand(testutil.MatchCommand("go", "mod", "tidy")).Times(1).Return(nil)
		m.EXPECT().RunCommand(gomock.Any()).Times(1).DoAndReturn(writeBinaryOnBuild("./main.go:2:6: can inline main\n"))

		bs := NewBuildService(zaptest.NewLogger(t), BuildEnvironmentConfig{}, store)
		bs.cmdRunner = m

		res1, err := bs.Build(context.Background(), newFiles(), BuildOptions{CompilerOptions: opts})
		require.NoError(t, err)
		require.Equal(t, "./main.go:2:6: can inline main\n", res1.CompilerOutput)

		res2, err := bs.Build(context.Background(), newFiles(), BuildOptions{CompilerOptions: opts})
		require.NoError(t, err)
		require.Equal(t, res1, res2)
	})

	t.Run("4. pre-existing oversized sidecar returns bounded output from cache", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		baseDir := t.TempDir()
		store, err := storage.NewLocalStorage(zaptest.NewLogger(t), baseDir)
		require.NoError(t, err)

		opts, err := ParseCompilerOptions("-gcflags=-m")
		require.NoError(t, err)
		aid, err := storage.GetArtifactID(newFiles(), opts...)
		require.NoError(t, err)

		ws, err := store.CreateWorkspace(aid, newFiles())
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(ws.BinaryPath, []byte("wasm"), 0744))
		sidecarPath := filepath.Join(filepath.Dir(ws.BinaryPath), aid.Ext("stderr"))
		require.NoError(t, os.WriteFile(sidecarPath, bytes.Repeat([]byte("x"), storage.DefaultMaxCompilerOutputSize*2), 0744))

		bs := NewBuildService(zaptest.NewLogger(t), BuildEnvironmentConfig{}, store)
		bs.cmdRunner = NewMockCommandRunner(ctrl) // 0 commands expected

		res, err := bs.Build(context.Background(), newFiles(), BuildOptions{CompilerOptions: opts})
		require.NoError(t, err)
		require.LessOrEqual(t, len(res.CompilerOutput), storage.DefaultMaxCompilerOutputSize)
		require.True(t, strings.HasSuffix(res.CompilerOutput, storage.CompilerOutputTruncatedMarker))
	})

	t.Run("5. legacy cached entry with options and missing sidecar rebuilds once then caches", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		baseDir := t.TempDir()
		store, err := storage.NewLocalStorage(zaptest.NewLogger(t), baseDir)
		require.NoError(t, err)

		opts, err := ParseCompilerOptions("-trimpath")
		require.NoError(t, err)
		aid, err := storage.GetArtifactID(newFiles(), opts...)
		require.NoError(t, err)

		// Pre-populate binary without .stderr sidecar (legacy cache entry).
		ws, err := store.CreateWorkspace(aid, newFiles())
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(ws.BinaryPath, []byte("legacy-wasm"), 0744))

		m := NewMockCommandRunner(ctrl)
		m.EXPECT().RunCommand(testutil.MatchCommand("go", "mod", "tidy")).Times(1).Return(nil)
		m.EXPECT().RunCommand(gomock.Any()).Times(1).DoAndReturn(writeBinaryOnBuild(""))

		bs := NewBuildService(zaptest.NewLogger(t), BuildEnvironmentConfig{}, store)
		bs.cmdRunner = m

		// 1st call rebuilds because sidecar is missing.
		res1, err := bs.Build(context.Background(), newFiles(), BuildOptions{CompilerOptions: opts})
		require.NoError(t, err)
		require.Empty(t, res1.CompilerOutput)

		// 2nd call hits cache with 0 commands.
		res2, err := bs.Build(context.Background(), newFiles(), BuildOptions{CompilerOptions: opts})
		require.NoError(t, err)
		require.Equal(t, res1, res2)
	})

	t.Run("6. failed sidecar write leaves no final sidecar, next call rebuilds with full diagnostics, third hits cache", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		baseDir := t.TempDir()
		realStore, err := storage.NewLocalStorage(zaptest.NewLogger(t), baseDir)
		require.NoError(t, err)

		opts, err := ParseCompilerOptions("-gcflags=-m")
		require.NoError(t, err)
		aid, err := storage.GetArtifactID(newFiles(), opts...)
		require.NoError(t, err)

		sidecarPath := filepath.Join(baseDir, "goplay-builds", "bin", aid.Ext("stderr"))
		failOnce := true
		store := testStorage{
			getArtifact:       realStore.GetArtifact,
			getArtifactBinary: realStore.GetArtifactBinary,
			createWorkspace:   realStore.CreateWorkspace,
			clean:             realStore.Clean,
			setArtifact: func(id storage.ArtifactID, e *storage.Artifact) error {
				if failOnce {
					failOnce = false
					return errors.New("simulated sidecar write error")
				}
				return realStore.SetArtifact(id, e)
			},
		}

		m := NewMockCommandRunner(ctrl)
		gomock.InOrder(
			m.EXPECT().RunCommand(testutil.MatchCommand("go", "mod", "tidy")).Return(nil),
			m.EXPECT().RunCommand(gomock.Any()).DoAndReturn(writeBinaryOnBuild("expected diagnostics\n")),
			m.EXPECT().RunCommand(testutil.MatchCommand("go", "mod", "tidy")).Return(nil),
			m.EXPECT().RunCommand(gomock.Any()).DoAndReturn(writeBinaryOnBuild("expected diagnostics\n")),
		)

		bs := NewBuildService(zaptest.NewLogger(t), BuildEnvironmentConfig{}, store)
		bs.cmdRunner = m

		// 1st call fails during SetArtifact and must not leave a final sidecar.
		_, err = bs.Build(context.Background(), newFiles(), BuildOptions{CompilerOptions: opts})
		require.EqualError(t, err, "simulated sidecar write error")
		_, statErr := os.Stat(sidecarPath)
		require.True(t, os.IsNotExist(statErr), "failed first write must leave no final sidecar")

		// 2nd call rebuilds and returns complete diagnostics.
		res2, err := bs.Build(context.Background(), newFiles(), BuildOptions{CompilerOptions: opts})
		require.NoError(t, err)
		require.Equal(t, "expected diagnostics\n", res2.CompilerOutput)

		// 3rd call hits cache with 0 commands and returns complete diagnostics.
		res3, err := bs.Build(context.Background(), newFiles(), BuildOptions{CompilerOptions: opts})
		require.NoError(t, err)
		require.Equal(t, res2, res3)
	})
}

func TestBuildService_getEnvironmentVariables(t *testing.T) {
	cases := map[string]struct {
		includedVars osutil.EnvironmentVariables
		check        func(t *testing.T, included osutil.EnvironmentVariables, result []string)
	}{
		"include vars": {
			includedVars: osutil.EnvironmentVariables{
				"FOOBAR": "BAZ",
				"GOOS":   "stub-value",
			},
			check: func(t *testing.T, included osutil.EnvironmentVariables, result []string) {
				got := osutil.SplitEnvironmentValues(result)
				expect := included.Concat(predefinedBuildVars)
				require.Equal(t, expect, got)
			},
		},
		"ignore vars if empty": {
			check: func(t *testing.T, _ osutil.EnvironmentVariables, result []string) {
				got := osutil.SplitEnvironmentValues(result)
				require.Equal(t, predefinedBuildVars, got)
			},
		},
	}

	for n, c := range cases {
		t.Run(n, func(t *testing.T) {
			cfg := BuildEnvironmentConfig{
				IncludedEnvironmentVariables: c.includedVars,
			}
			svc := NewBuildService(zaptest.NewLogger(t), cfg, nil)
			got := svc.getEnvironmentVariables()
			c.check(t, c.includedVars, got)
		})
	}
}

func mustArtifactID(t *testing.T, files map[string][]byte, opts BuildOptions) storage.ArtifactID {
	t.Helper()
	a, err := storage.GetArtifactID(files, opts.CompilerOptions...)
	require.NoError(t, err)
	return a
}

func TestBuildError_Error(t *testing.T) {
	msg := "test"
	require.Equal(t, msg, newBuildError(msg).Error())
}
