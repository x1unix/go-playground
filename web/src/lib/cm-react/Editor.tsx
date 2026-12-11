import React from 'react'

import { indentWithTab } from '@codemirror/commands'
import { EditorState, type Extension, type StateEffect } from '@codemirror/state'
import { EditorView, keymap, type ViewUpdate } from '@codemirror/view'
import { getCM } from '@replit/codemirror-vim'
import type { Range } from 'vscode-languageserver-protocol'

import { basicSetup } from './extensions/basic'
import { highlightField } from './extensions/highlight'
import { editorVscodeKeymap, newInputModeCompartment } from './extensions/input'
import { newIndentationCompartment } from './extensions/indentation'
import { newBufferDiagnosticsRenderer } from './extensions/linter'
import { newReadOnlyCompartment } from './extensions/readonly'
import { newSyntaxCompartment } from './extensions/syntax'
import {
  defaultFontFamily,
  defaultThemeStyles,
  getAutocompletePluginTheme,
  newThemeCompartment,
} from './extensions/themes'
import {
  type DocumentCommandHandler,
  newEditorZoomListener,
  newHotkeyHandler,
  registerVimCommands,
} from './extensions/hotkeys'
import {
  newBufferStateFieldExtension,
  newBufferStateFromSnapshot,
  getBufferState,
  hasBufferState,
  setBufferStateEffect,
  checkBufferStateChanges,
} from './buffers/state'
import { BufferStateStore } from './buffers/store'

import { type EditorProps, type Document, defaultEditorPreferences } from './props'
import { CommandType, EventType, LoadState } from './types/events'
import type { ColorScheme, InputMode, Position } from './types/common'
import { docFromString } from './utils'
import { CMEditorRemote } from './remote'
import type { BufferState } from './buffers/types'
import { newAutocompleteExtensions } from './autocomplete'

import '@vscode/codicons/dist/codicon.css'
import classes from './Editor.module.css'

const keyBindings = [indentWithTab, ...editorVscodeKeymap]
const corePlugins = [defaultThemeStyles, highlightField, keymap.of(keyBindings)]

interface State {
  isLoading: boolean
}

export class Editor extends React.Component<EditorProps, State> {
  private readonly containerRef = React.createRef<HTMLDivElement>()
  private readonly extensions: Extension[]
  private readonly buffMgr: BufferStateStore
  private remote: CMEditorRemote
  private editor?: EditorView
  private completionSourceStatus?: LoadState

  state: State = {
    isLoading: false,
  }

  currentFont(): string {
    return this.props.preferences?.fontFamily ?? defaultFontFamily
  }

  currentColorScheme(): ColorScheme {
    return this.props.preferences?.colorScheme ?? 'light'
  }

  constructor(props: EditorProps) {
    super(props)

    const { store, preferences, value } = props
    this.buffMgr = store ?? new BufferStateStore()

    const changeHandlerExt = EditorView.updateListener.of((update) => {
      this.handleViewUpdate(update)
    })

    // Preinit remote as it is a dependency for extensions.
    this.remote = new CMEditorRemote(this.buffMgr, this.props.formatter)

    // Create hotkey handler and register custom commands.
    const docCmdHandler: DocumentCommandHandler = (cmd, doc) => {
      this.props.onCommand?.(
        {
          type: cmd,
          doc,
        },
        this.remote,
      )
    }

    const hotkeyHandler = newHotkeyHandler(docCmdHandler)
    registerVimCommands(docCmdHandler)

    // Initialize extensions for a current buffer.
    // TODO: impl minimap
    this.extensions = [
      hotkeyHandler, // Should be on top to avoid overlap with builtin keymap.
      newReadOnlyCompartment(props.readonly),
      newInputModeCompartment(preferences?.inputMode),
      newIndentationCompartment(preferences?.tabSize),
      newBufferStateFieldExtension(() => ({
        props: this.props,
      })),
      newBufferDiagnosticsRenderer(() => this.props.linter),
      ...basicSetup({
        completion: false,
        foldGutter: {
          openText: '\ueab4',
          closedText: '\ueab6',
        },
        lineNumbers: {
          formatNumber: (lineNo, state) => {
            const prefs = this.props.preferences
            if (prefs?.inputMode !== 'vim' || !prefs?.vimUseRelativeLineNumbers) {
              // Use classic format
              return lineNo.toString()
            }

            if (lineNo > state.doc.lines) {
              return '0'
            }
            const cursorLine = state.doc.lineAt(state.selection.asSingle().ranges[0].to).number
            if (lineNo === cursorLine) {
              // Vim shows real line number for a current line.
              return lineNo.toString()
            }

            return Math.abs(cursorLine - lineNo).toString()
          },
          domEventHandlers: {
            click: (view, line) => {
              this.props.onEvent?.({
                type: EventType.GutterClick,
                position: {
                  line: view.state.doc.lineAt(line.from).number,
                  column: 1,
                },
              })
              return true
            },
          },
        },
      }),
      ...newAutocompleteExtensions({
        enabled: preferences?.autocompleteEnabled ?? defaultEditorPreferences.autocompleteEnabled,
        theme: getAutocompletePluginTheme(this.currentColorScheme()),
        source: () => this.props.autocomplete,
        isCurrentPath: (path) => this.isCurrentPath(path),
        onStatus: (status, error) => this.emitCompletionSourceStatus(status, error),
      }),
      newEditorZoomListener({
        currentSize: () => this.props.preferences?.fontSize ?? defaultEditorPreferences.fontSize,
        handler: (newSize) => {
          this.props.onCommand?.(
            {
              type: CommandType.EditorZoom,
              newSize,
            },
            this.remote,
          )
        },
      }),
      ...corePlugins,
      newSyntaxCompartment(value?.path),
      newThemeCompartment(preferences),
      changeHandlerExt,
    ]

    this.props.autocomplete?.setStatusCallback?.((status, error) => {
      this.emitCompletionSourceStatus(status, error)
    })
  }

  private getInitialEditorState() {
    return EditorState.create({
      extensions: this.extensions,
    })
  }

  private editorStateForDocument(doc?: Document) {
    if (!doc) {
      // Reset as no active document but still keep extensions state from previous state.
      const stateData = newBufferStateFromSnapshot(this.editor?.state, undefined)
      const state = this.getInitialEditorState()
      return { state, stateData, isCached: false }
    }

    const { path, content } = doc
    const cachedState = this.buffMgr.get(path)
    if (cachedState && hasBufferState(cachedState)) {
      const stateData = getBufferState(cachedState)
      return { state: cachedState, stateData, isCached: true }
    }

    const state = EditorState.create({
      // CM require lines to be split manually.
      doc: docFromString(content),
      extensions: this.extensions,
    })

    // Extend document state data for a new file from a previous state.
    const stateData = newBufferStateFromSnapshot(this.editor?.state, path)
    return { state, stateData, isCached: false }
  }

  componentDidMount() {
    if (!this.containerRef.current) {
      return
    }

    // const [langWorker, workerDisposer] = spawnLanguageWorker()
    const { value } = this.props
    this.editor = new EditorView({
      parent: this.containerRef.current,
      state: value && this.editorStateForDocument(value).state,
    })

    this.remote.setEditorView(this.editor)

    this.props.onMount?.(this.remote)

    // If BufferState field it not defined in EditorState, state will create
    // a new copy with current props every time it was queried instead of doing that just once per state.
    // This breaks change detection and to avoid that, we should explicitly set it every time.
    const effects: Array<StateEffect<any>> = [setBufferStateEffect(this.props)]

    this.editor.dispatch({
      effects,
    })

    // Emit initial events
    // TODO: broadcast per-document vim mode on document change.
    this.emitCursorPosChanged(this.editor?.state)
    this.onInputModeChanged(this.props.preferences?.inputMode ?? 'default')

    // Finally, focus.
    this.editor?.focus()
  }

  componentWillUnmount() {
    this.editor?.destroy()
    this.buffMgr.clear()
    this.props.onUnmount?.()
  }

  /**
   * Applies updates on EditorState based on prop changes.
   */
  componentDidUpdate(prevProps: Readonly<EditorProps>) {
    if (prevProps === this.props) {
      // Ignore re-render caused by setState for loading screen.
      return
    }

    if (this.state.isLoading || !this.editor) {
      // We can't do much without editor instance or when editor is loading required resources.
      return
    }

    let { value: prevFile } = prevProps
    const { value: newFile, formatter } = this.props

    this.remote.setFormatter(formatter)
    const workspaceChanged = prevProps.workspaceKey !== this.props.workspaceKey
    // Cache invalidation on workspace change.
    if (workspaceChanged) {
      this.buffMgr.clear()
      this.props.autocomplete?.clear()
      prevFile = undefined
    }

    const fileChanged = prevFile?.path !== newFile?.path

    if (!workspaceChanged && fileChanged && prevFile) {
      const { state } = this.editor
      // Ignore persist of previous state, if it's a default editor state (not from a file).
      // E.g. when made using getInitialEditorState().
      if (hasBufferState(this.editor.state)) {
        // Skip persist previous document was marked for cache eviction.
        // Happens during delete of current file and switch to a new one.
        if (!this.buffMgr.unevict(prevFile.path)) {
          this.buffMgr.setState(prevFile.path, state)
        }
      }
    }

    let currentStateData: BufferState
    if (fileChanged) {
      // getStateForFile creates a new, blank state for documents that weren't previously cached.
      // That means it should be called only during document switch.
      // Otherwise - change detector will always compare against a default state, triggering constant updates.
      const { state, stateData } = this.editorStateForDocument(newFile)
      currentStateData = stateData

      // Effects can be dispatched only on mounted
      this.editor.setState(state)
    } else {
      // Compare current state if document is not changed.
      currentStateData = getBufferState(this.editor.state)
    }

    const { effects, isChanged } = checkBufferStateChanges({
      props: this.props,
      buffState: currentStateData,
    })
    if (!isChanged) {
      return
    }

    this.editor.dispatch({ effects })

    // Check if input mode has been changed
    // skip if change triggered when compartment is updated in for a different file.
    const currentMode = this.props.preferences?.inputMode ?? 'default'
    const prevMode = currentStateData.preferences?.inputMode
    if (prevMode && currentMode !== prevMode) {
      this.onInputModeChanged(currentMode, prevMode)
    }

    if (fileChanged) {
      // Sync state cursor to status bar.
      this.emitCursorPosChanged(this.editor?.state)
      this.editor?.focus()
    }
  }

  private handleViewUpdate({ docChanged, selectionSet, state, startState, changes }: ViewUpdate) {
    if (selectionSet) {
      this.emitCursorPosChanged(state)
    }

    if (!docChanged) {
      return
    }

    const docState = getBufferState(state)
    if (!docState.isInitialised || !docState.fileName) {
      // Skip on-change hook for uninitialized buffers.
      return
    }

    if (docState.fileName !== this.props.value?.path) {
      console.warn('onChange was triggered for a file that is different from a selected current one', {
        current: this.props.value?.path,
        affected: docState.fileName,
      })
      return
    }

    const lineChanges: Range[] = []
    let changesCount = 0
    let isFullReplace = false
    const prevDoc = startState.doc
    changes.iterChangedRanges((fromA, toA) => {
      changesCount++
      if (changesCount === 1 && fromA === 0 && toA === prevDoc.length) {
        isFullReplace = true
      }

      const safeTo = Math.min(Math.max(fromA, toA), prevDoc.length)
      const startLine = prevDoc.lineAt(fromA)
      const endLine = prevDoc.lineAt(safeTo)
      lineChanges.push({
        start: {
          line: startLine.number - 1,
          character: fromA - startLine.from,
        },
        end: {
          line: endLine.number - 1,
          character: safeTo - endLine.from,
        },
      })
    })

    this.props.autocomplete?.handleDocumentUpdate({
      path: docState.fileName,
      changes: lineChanges,
      isFlush: isFullReplace && changesCount === 1,
    })

    this.props.onChange?.({
      path: docState.fileName,
      language: docState.syntax,
      text: state.doc,
    })
  }

  private isCurrentPath(path: string) {
    if (this.props.value?.path !== path) {
      return false
    }

    if (!this.editor) {
      return true
    }

    const fileName = getBufferState(this.editor.state).fileName
    return !fileName || fileName === path
  }

  private emitCompletionSourceStatus(status: LoadState, error?: string) {
    const repeated = this.completionSourceStatus === status
    if (repeated && status !== LoadState.Error) {
      return
    }

    this.completionSourceStatus = status
    if (status === LoadState.Error) {
      this.props.onEvent?.({
        type: EventType.CompletionSourceStatus,
        status,
        error: error ?? 'Unknown completion source error',
      })
      return
    }

    this.props.onEvent?.({
      type: EventType.CompletionSourceStatus,
      status,
    })
  }

  private emitCursorPosChanged(state?: EditorState) {
    const { onEvent } = this.props
    if (!onEvent) {
      return
    }

    let position: Position = {
      line: 0,
      column: 0,
    }

    if (state) {
      // See: https://discuss.codemirror.net/t/get-cursor-position-line-column/6519/3
      const { doc, selection } = state
      const cursor = doc.lineAt(selection.main.head)

      position = {
        line: cursor.number,
        column: selection.main.head - cursor.from + 1, // Column should start at line 1
      }
    }

    onEvent({
      type: EventType.CursorPositionChanged,
      position,
    })
  }

  private onInputModeChanged(currentMode: InputMode, prevMode?: InputMode) {
    this.props.onEvent?.({
      type: EventType.InputModeChanged,
      mode: currentMode,
      prevMode,
    })

    if (!this.editor) return

    switch (currentMode) {
      case 'vim': {
        const vimCm = getCM(this.editor)
        vimCm?.on('vim-mode-change', (e: { mode: string; subMode: string }) => {
          this.props.onEvent?.({
            type: EventType.VimModeChanged,
            ...e,
          })
        })

        // FIXME: command events are emitted on editor keypress, not a command key
        //
        // vimCm?.on('vim-keypress', (key: string) => {
        //   console.log('vim-keypress')
        //   this.props.onEvent?.({
        //     type: EventType.VimInputCommandPress,
        //     key,
        //   })
        // })
        //
        // vimCm?.on('vim-command-done', () => {
        //   console.log('vim-cmd-done')
        //   this.props.onEvent?.({
        //     type: EventType.VimInputCommandDone,
        //   })
        // })
        break
      }
      case 'emacs': {
        //TOOD: hook-up emacs events
        break
      }
      default:
        return
    }
  }

  render() {
    const prefs = this.props.preferences
    return (
      <div
        ref={this.containerRef}
        className={classes['gpg-Editor']}
        data-theme={this.currentColorScheme()}
        data-font-ligatures={!!prefs?.fontLigatures}
        style={{ '--cm-tooltip-code-font': this.currentFont() } as React.CSSProperties}
      />
    )
  }
}
