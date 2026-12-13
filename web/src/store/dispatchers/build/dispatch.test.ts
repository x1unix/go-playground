import { beforeEach, describe, expect, test, vi } from 'vitest'

import { TargetType } from '~/services/config'
import client from '~/services/api'
import { type State } from '~/store/state'
import { runFileDispatcher } from './dispatch'

vi.mock('~/services/api', () => ({
  default: {
    format: vi.fn(),
    run: vi.fn(),
    build: vi.fn(),
  },
  EvalEventKind: {
    Stdout: 'stdout',
    Stderr: 'stderr',
  },
}))

vi.mock('./utils', () => ({
  fetchWasmWithProgress: vi.fn(),
  lastElem: vi.fn(),
  hasProgramTimeoutError: vi.fn(() => false),
  newStdoutHandler: vi.fn(),
  runTimeoutNs: 0,
}))

vi.mock('~/workers/go/client', () => ({
  createStdio: vi.fn(),
  GoProcess: vi.fn(() => ({
    start: vi.fn(() => Promise.resolve(0)),
    terminate: vi.fn(),
  })),
}))

const buildMockState = (overrides: Partial<State>): State =>
  ({
    settings: {
      darkMode: false,
      useSystemTheme: false,
      autoSave: false,
      autoFormat: false,
      enableVimMode: false,
      goProxyUrl: '',
    },
    runTarget: {
      target: TargetType.WebAssembly,
    },
    workspace: {
      generation: 0,
      selectedFile: 'main.go',
      files: {
        'main.go': 'package main\nfunc main() {}\n',
      },
    },
    ...overrides,
  }) as State

describe('runFileDispatcher compilerOptions handling', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.mocked(client.build).mockRejectedValue(new Error('stop after build call'))
  })

  test('ignores stored compilerOptions on auto-WASM override from Server target', async () => {
    const dispatch = vi.fn()
    const files = {
      'main.go': '//go:build js && wasm\npackage main\nfunc main() {}\n',
    }
    const state = buildMockState({
      runTarget: {
        target: TargetType.Server,
        opts: {
          compilerOptions: "-gcflags='all=-N -l'",
        },
      },
      workspace: {
        generation: 0,
        selectedFile: 'main.go',
        files,
      },
    })

    await runFileDispatcher(dispatch, () => state)

    expect(client.build).toHaveBeenCalledTimes(1)
    expect(client.build).toHaveBeenCalledWith(files, undefined)
  })

  test('sends trimmed compilerOptions when WebAssembly target is explicitly selected', async () => {
    const dispatch = vi.fn()
    const files = {
      'main.go': 'package main\nfunc main() {}\n',
    }
    const state = buildMockState({
      runTarget: {
        target: TargetType.WebAssembly,
        opts: {
          compilerOptions: "  -gcflags='-N -l' -trimpath  ",
        },
      },
      workspace: {
        generation: 0,
        selectedFile: 'main.go',
        files,
      },
    })

    await runFileDispatcher(dispatch, () => state)

    expect(client.build).toHaveBeenCalledTimes(1)
    expect(client.build).toHaveBeenCalledWith(files, "-gcflags='-N -l' -trimpath")
  })

  test('sends empty string when explicit WebAssembly compilerOptions is whitespace only', async () => {
    const dispatch = vi.fn()
    const files = {
      'main.go': 'package main\nfunc main() {}\n',
    }
    const state = buildMockState({
      runTarget: {
        target: TargetType.WebAssembly,
        opts: {
          compilerOptions: '   ',
        },
      },
      workspace: {
        generation: 0,
        selectedFile: 'main.go',
        files,
      },
    })

    await runFileDispatcher(dispatch, () => state)

    expect(client.build).toHaveBeenCalledTimes(1)
    expect(client.build).toHaveBeenCalledWith(files, '')
  })
})
