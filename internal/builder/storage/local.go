package storage

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/pkg/errors"
	"github.com/tevino/abool"
	"go.uber.org/zap"
)

const (
	srcDirName  = "src"
	binDirName  = "bin"
	workDirName = "goplay-builds"

	maxCleanTime = time.Second * 10
	perm         = 0744
)

type cachedFile struct {
	io.ReadCloser

	size    int64
	useLock *sync.Mutex
}

func (c cachedFile) Size() int64 {
	return c.size
}

func (c cachedFile) Read(p []byte) (n int, err error) {
	c.useLock.Lock()
	defer c.useLock.Unlock()
	return c.ReadCloser.Read(p)
}

// LocalStorage is local build artifact storage
type LocalStorage struct {
	log                   *zap.Logger
	useLock               *sync.Mutex
	dirty                 *abool.AtomicBool
	gcRun                 *abool.AtomicBool
	workDir               string
	srcDir                string
	binDir                string
	maxCompilerOutputSize int
}

// LocalStorageOption configures LocalStorage behavior.
type LocalStorageOption func(*LocalStorage)

// WithMaxCompilerOutputSize sets the maximum byte budget for stored and read
// compiler diagnostic output sidecars. Non-positive values keep the default.
func WithMaxCompilerOutputSize(limit int) LocalStorageOption {
	return func(s *LocalStorage) {
		if limit > 0 {
			s.maxCompilerOutputSize = limit
		}
	}
}

// NewLocalStorage constructs new local storage
func NewLocalStorage(log *zap.Logger, baseDir string, opts ...LocalStorageOption) (ls *LocalStorage, err error) {
	var isDirty bool
	logger := log.Named("storage")
	workDir := filepath.Join(baseDir, workDirName)
	if err = os.MkdirAll(workDir, perm); err != nil {
		if !os.IsExist(err) {
			return nil, errors.Wrap(err, "failed to create temporary build directory for WASM compiler")
		}
	}

	isDirty, err = isDirDirty(workDir)
	if err != nil {
		logger.Error("failed to check if work dir is dirty", zap.Error(err))
	}

	if isDirty {
		logger.Info("storage directory is not empty and dirty")
	}

	store := &LocalStorage{
		log:                   logger,
		workDir:               workDir,
		useLock:               &sync.Mutex{},
		dirty:                 abool.NewBool(isDirty),
		gcRun:                 abool.NewBool(false),
		binDir:                filepath.Join(workDir, binDirName),
		srcDir:                filepath.Join(workDir, srcDirName),
		maxCompilerOutputSize: DefaultMaxCompilerOutputSize,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(store)
		}
	}

	return store, nil
}

func (s LocalStorage) maxOutputSize() int {
	return ResolveMaxCompilerOutputSize(s.maxCompilerOutputSize)
}

func isDirDirty(dir string) (bool, error) {
	items, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return false, nil
	}

	if err != nil {
		return false, err
	}

	return len(items) > 0, nil
}

func (s LocalStorage) getOutputLocation(id ArtifactID) string {
	return filepath.Join(s.binDir, id.Ext(ExtWasm))
}

func (s LocalStorage) getCompilerOutputLocation(id ArtifactID) string {
	return filepath.Join(s.binDir, id.Ext("stderr"))
}

func (s LocalStorage) openArtifactBinary(id ArtifactID) (cachedFile, error) {
	f, err := os.Open(s.getOutputLocation(id))
	if os.IsNotExist(err) {
		return cachedFile{}, ErrNotExists
	}
	if err != nil {
		return cachedFile{}, err
	}

	stat, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return cachedFile{}, err
	}

	return cachedFile{
		ReadCloser: f,
		size:       stat.Size(),
		useLock:    s.useLock,
	}, nil
}

// GetArtifactBinary implements StoreProvider interface.
func (s LocalStorage) GetArtifactBinary(id ArtifactID) (ReadCloseSizer, error) {
	s.useLock.Lock()
	defer s.useLock.Unlock()

	f, err := s.openArtifactBinary(id)
	if err != nil {
		return nil, err
	}

	return f, nil
}

// GetArtifact implements StoreProvider interface.
func (s LocalStorage) GetArtifact(id ArtifactID) (*Artifact, error) {
	s.useLock.Lock()
	defer s.useLock.Unlock()

	contents, err := s.openArtifactBinary(id)
	if err != nil {
		return nil, err
	}

	data, hasOutput, err := readBoundedFile(s.getCompilerOutputLocation(id), s.maxOutputSize())
	if err != nil {
		_ = contents.Close()
		return nil, err
	}

	return &Artifact{
		Contents:          contents,
		CompilerOutput:    data,
		HasCompilerOutput: hasOutput,
	}, nil
}

// SetArtifact implements StoreProvider interface.
func (s LocalStorage) SetArtifact(id ArtifactID, e *Artifact) error {
	s.useLock.Lock()
	defer s.useLock.Unlock()

	if e == nil {
		return nil
	}

	if err := os.MkdirAll(s.binDir, perm); err != nil && !os.IsExist(err) {
		return fmt.Errorf("failed to create artifact directory: %w", err)
	}

	if !e.HasCompilerOutput && len(e.CompilerOutput) == 0 {
		if err := os.Remove(s.getCompilerOutputLocation(id)); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}

	maxSize := s.maxOutputSize()
	output := e.CompilerOutput
	if len(output) > maxSize {
		output = TruncateCompilerOutput(output, maxSize)
	}

	return writeFileAtomic(s.binDir, s.getCompilerOutputLocation(id), output, perm)
}

var writeTempFileContent = func(f *os.File, data []byte) error {
	_, err := f.Write(data)
	return err
}

func writeFileAtomic(dir, destPath string, data []byte, filePerm os.FileMode) error {
	tmpFile, err := os.CreateTemp(dir, filepath.Base(destPath)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmpFile.Chmod(filePerm); err != nil {
		_ = tmpFile.Close()
		return err
	}

	if err := writeTempFileContent(tmpFile, data); err != nil {
		_ = tmpFile.Close()
		return err
	}

	if err := tmpFile.Close(); err != nil {
		return err
	}

	if err := os.Rename(tmpName, destPath); err != nil {
		return err
	}

	cleanup = false
	return nil
}

// CreateWorkspace implements storage interface
func (s LocalStorage) CreateWorkspace(id ArtifactID, files map[string][]byte) (*Workspace, error) {
	s.useLock.Lock()
	defer s.useLock.Unlock()
	s.dirty.Set() // mark storage as dirty

	// Ensure bin dir exists
	if err := os.MkdirAll(s.binDir, perm); err != nil {
		if !os.IsExist(err) {
			s.log.Error("failed to create a binary directory",
				zap.Stringer("artifact", id),
				zap.String("dir", s.binDir),
				zap.Error(err),
			)

			return nil, fmt.Errorf("failed to create artifact directory: %w", err)
		}
	}

	// Write entries
	tmpSrcDir := filepath.Join(s.srcDir, id.String())
	if err := os.MkdirAll(tmpSrcDir, perm); err != nil {
		if !os.IsExist(err) {
			s.log.Error("failed to create a temporary build directory",
				zap.Stringer("artifact", id),
				zap.String("dir", tmpSrcDir),
				zap.Error(err),
			)

			return nil, fmt.Errorf("failed to create temporary build directory: %w", err)
		}

		s.log.Debug("build directory already exists", zap.Stringer("artifact", id))
	}

	wasmLocation := s.getOutputLocation(id)
	fileNames := make([]string, 0, len(files))

	for name, data := range files {
		if err := createParentDir(tmpSrcDir, name); err != nil {
			return nil, err
		}

		filePath := filepath.Join(tmpSrcDir, name)
		fileNames = append(fileNames, filePath)
		if err := os.WriteFile(filePath, data, perm); err != nil {
			if err := os.RemoveAll(tmpSrcDir); err != nil {
				s.log.Warn("failed to remove workspace", zap.String("dir", tmpSrcDir), zap.Error(err))
			}

			s.log.Error(
				"failed to save source file",
				zap.Stringer("artifact", id),
				zap.String("file", filePath),
				zap.Error(err),
			)

			return nil, fmt.Errorf("failed to store file %q: %w", name, err)
		}
	}

	return &Workspace{
		WorkDir:    tmpSrcDir,
		BinaryPath: wasmLocation,
		Files:      fileNames,
	}, nil
}

func (s LocalStorage) clean() error {
	if !s.dirty.IsSet() {
		s.log.Debug("storage is not dirty, skipping")
		return nil
	}

	s.log.Debug("cleanup start")
	t := time.AfterFunc(maxCleanTime, func() {
		s.log.Warn("cleanup timeout exceeded", zap.Duration("timeout", maxCleanTime))
	})
	s.useLock.Lock()
	defer s.useLock.Unlock()
	defer t.Stop()

	// cleanup sources and binaries
	for _, dir := range []string{s.srcDir, s.binDir} {
		if err := os.RemoveAll(dir); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return errors.Wrapf(err, "failed to remove %q", dir)
		}

		s.log.Debug("cleaner: removed directory", zap.String("dir", dir))
	}

	s.dirty.UnSet() // remove dirty flag
	s.log.Debug("cleaner: cleanup end")
	return nil
}

// CleanJobName implements builder.Cleaner interface.
func (s LocalStorage) CleanJobName() string {
	return "storage"
}

// Clean implements' builder.Cleaner interface.
func (s LocalStorage) Clean(ctx context.Context) error {
	s.gcRun.Set()
	if err := ctx.Err(); err != nil {
		return err
	}

	return s.clean()
}

func createParentDir(workDir, fileName string) error {
	dirName := filepath.Dir(fileName)
	if dirName == "." {
		return nil
	}

	absDirName := filepath.Join(workDir, dirName)
	if err := os.MkdirAll(absDirName, perm); err != nil {
		return fmt.Errorf("can't create %q: %s", absDirName, err)
	}

	return nil
}
