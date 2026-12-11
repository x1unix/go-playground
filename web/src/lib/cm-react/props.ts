import type { BufferStateStore } from './buffers/store'
import { defaultThemeConfig } from './extensions/themes'
import type { LinterConfig } from './extensions/linter'
import type { EditorAutocompleteSource } from './types/autocomplete'
import type { DocumentState, InputMode, ColorScheme, EditorRemote } from './types/common'
import type { EditorEvent, EditorCommand } from './types/events'

export type { Text } from '@codemirror/state'

export interface Document {
  /**
   * Absolute document file path.
   */
  path: string

  /**
   * Function or value to retreive initial value.
   *
   * Used once to populate initial editor contents.
   */
  content: string
}

export const defaultEditorPreferences: Readonly<EditorPreferences> = {
  ...defaultThemeConfig,
  inputMode: 'default',
  tabSize: 4,
  autocompleteEnabled: true,
  showLineNumbers: true,
}

export interface EditorPreferences {
  /**
   * Editor color scheme variant (dark or light).
   */
  colorScheme: ColorScheme

  /**
   * Editor font family.
   */
  fontFamily: string

  /**
   * Editor font size.
   */
  fontSize: number

  /**
   * Tab size.
   */
  tabSize: number

  /** Whether to offer code completions. */
  autocompleteEnabled: boolean

  /**
   * Enable font ligatures
   */
  fontLigatures?: boolean

  /**
   * Controls whether editor should use regular or vim/emacs input mode.
   *
   * Regular is default mode.
   */
  inputMode: InputMode

  /**
   * Use system clipboard for vim yank and paste.
   */
  vimUseSystemClipboard?: boolean

  /**
   * Use relative line numbers for Vim mode.
   */
  vimUseRelativeLineNumbers?: boolean

  /**
   * Whether to show line numbers.
   */
  showLineNumbers: boolean
}

export interface EditorProps {
  /**
   * Editor appearance preferences.
   */
  preferences?: EditorPreferences

  /**
   * Whether content is read-only and not editable.
   */
  readonly?: boolean

  /**
   * Custom per-document state store.
   *
   * Consumers can provide external instance to remove unused instances.
   */
  store?: BufferStateStore

  /**
   * Workspace identifier for document store state invalidation.
   *
   * Changing the workspace key will trigger document contents re-read.
   */
  workspaceKey?: string | number | null

  /**
   * Sets currently open document.
   *
   * [Document.content] is used only once to initialize file buffer contents.
   * Update the [workspaceKey] value to truncate buffer state.
   *
   * When file content is async function, content load error events can be observed with `onEvent` handler.
   */
  value?: Document

  /**
   * Document format function, triggered either by a hotkey or externally via EditorController.
   */
  formatter?: (doc: DocumentState) => Promise<string>

  /**
   * Diagnostics reporter handler.
   */
  linter?: LinterConfig

  /**
   * Completion and hover source implementation.
   */
  autocomplete?: EditorAutocompleteSource

  /**
   * Value change handler.
   */
  onChange?: (e: DocumentState) => void

  /**
   * Component mount hook.
   */
  onMount?: (r: EditorRemote) => void

  /**
   * Component unmount hook.
   */
  onUnmount?: () => void

  /**
   * Editor event handler.
   */
  onEvent?: (e: EditorEvent) => void

  /**
   * Editor command handler.
   *
   * Commands emitted by hotkeys and in Vim mode.
   */
  onCommand?: (cmd: EditorCommand, rem: EditorRemote) => void
}
