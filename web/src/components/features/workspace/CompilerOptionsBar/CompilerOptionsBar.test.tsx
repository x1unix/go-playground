import React from 'react'
import { act, cleanup, render, screen } from '@testing-library/react'
import { setIconOptions } from '@fluentui/react'
import userEvent from '@testing-library/user-event'
import { Provider } from 'react-redux'
import { applyMiddleware, createStore } from 'redux'
import thunk from 'redux-thunk'
import { afterEach, beforeEach, describe, expect, test } from 'vitest'

import config, { type RunTargetConfig, TargetType } from '~/services/config'
import { ActionType, newRunTargetChangeAction } from '~/store/actions'
import { CompilerOptionsBar } from './CompilerOptionsBar'

const renderBar = (initialRunTarget: RunTargetConfig, status = { loading: false, running: false }) => {
  const store = createStore(
    (
      state: { runTarget: RunTargetConfig; status: { loading: boolean; running: boolean } } = {
        runTarget: initialRunTarget,
        status,
      },
      action: ReturnType<typeof newRunTargetChangeAction>,
    ) => (action.type === ActionType.RUN_TARGET_CHANGE ? { ...state, runTarget: action.payload } : state),
    applyMiddleware(thunk),
  )

  render(
    <Provider store={store}>
      <CompilerOptionsBar />
    </Provider>,
  )

  return store
}

beforeEach(() => {
  setIconOptions({ disableWarnings: true })
  localStorage.clear()
  config._cache.clear()
})

afterEach(cleanup)

describe('CompilerOptionsBar', () => {
  test('is hidden outside WebAssembly mode', () => {
    renderBar({ target: TargetType.Server, opts: { compilerOptions: "-gcflags='-N -l'" } })
    expect(screen.queryByRole('textbox', { name: 'Compiler options' })).not.toBeInTheDocument()
  })

  test('uses safe placeholder without package patterns and persists edits on blur', async () => {
    const user = userEvent.setup()
    const store = renderBar({ target: TargetType.WebAssembly })

    const input = screen.getByRole('textbox', { name: 'Compiler options' })
    expect(input).toHaveAttribute('placeholder', "-gcflags='-N -l'")
    expect(screen.queryByRole('button', { name: 'Clear compiler options' })).not.toBeInTheDocument()

    await user.type(input, "-gcflags='-N -l'")
    expect(screen.getByRole('button', { name: 'Clear compiler options' })).toBeInTheDocument()

    await user.tab()
    expect(store.getState().runTarget.opts?.compilerOptions).toBe("-gcflags='-N -l'")

    config._cache.clear()
    expect(config.runTargetConfig.opts?.compilerOptions).toBe("-gcflags='-N -l'")
  })

  test('clears stored compiler options via clear button', async () => {
    const user = userEvent.setup()
    const store = renderBar({
      target: TargetType.WebAssembly,
      opts: { compilerOptions: "-gcflags='all=-N -l'" },
    })

    const input = screen.getByRole('textbox', { name: 'Compiler options' })
    expect(input).toHaveValue("-gcflags='all=-N -l'")

    const clearButton = screen.getByRole('button', { name: 'Clear compiler options' })
    await user.click(clearButton)

    expect(input).toHaveValue('')
    expect(store.getState().runTarget.opts?.compilerOptions).toBe('')
    expect(screen.queryByRole('button', { name: 'Clear compiler options' })).not.toBeInTheDocument()

    config._cache.clear()
    expect(config.runTargetConfig.opts?.compilerOptions).toBe('')
  })

  test('syncs input value when Redux runTarget compilerOptions changes', () => {
    const store = renderBar({
      target: TargetType.WebAssembly,
      opts: { compilerOptions: '-trimpath' },
    })

    const input = screen.getByRole('textbox', { name: 'Compiler options' })
    expect(input).toHaveValue('-trimpath')

    act(() => {
      store.dispatch(
        newRunTargetChangeAction({
          target: TargetType.WebAssembly,
          opts: { compilerOptions: "-ldflags='-s -w'" },
        }),
      )
    })

    expect(input).toHaveValue("-ldflags='-s -w'")
  })
})
