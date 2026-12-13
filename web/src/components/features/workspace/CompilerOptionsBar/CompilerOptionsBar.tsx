import React, { useCallback, useEffect, useMemo, useState } from 'react'
import {
  IconButton,
  Stack,
  Text,
  TextField,
  useTheme,
  type IButtonStyles,
  type ITextFieldStyles,
  type ITheme,
} from '@fluentui/react'
import { useDispatch, useSelector } from 'react-redux'

import { TargetType } from '~/services/config'
import { type State, newRunTargetChangeDispatcher } from '~/store'
import { getStyles } from './styles'

const createTextFieldStyles = (theme: ITheme, isDisabled: boolean): Partial<ITextFieldStyles> => {
  const { palette } = theme
  return {
    root: {
      width: '100%',
    },
    fieldGroup: {
      height: '28px',
      backgroundColor: isDisabled ? palette.neutralLighterAlt : undefined,
    },
    field: {
      selectors: {
        '::placeholder': {
          color: isDisabled ? palette.neutralQuaternary : palette.neutralTertiary,
          fontStyle: 'italic',
          opacity: 1,
        },
      },
    },
  }
}

const createClearButtonStyles = (theme: ITheme): IButtonStyles => ({
  root: {
    height: '28px',
    width: '28px',
    color: theme.semanticColors.bodySubtext,
  },
  rootHovered: {
    color: theme.semanticColors.bodyText,
  },
  icon: {
    fontSize: '12px',
  },
})

export const CompilerOptionsBar: React.FC = () => {
  const dispatch = useDispatch()
  const theme = useTheme()
  const runTarget = useSelector(({ runTarget }: State) => runTarget)
  const status = useSelector(({ status }: State) => status)

  const isWasmMode = runTarget.target === TargetType.WebAssembly
  const isDisabled = Boolean(status?.loading || status?.running)
  const savedCompilerOptions = runTarget.opts?.compilerOptions ?? ''

  const [compilerOptions, setCompilerOptions] = useState(savedCompilerOptions)

  useEffect(() => {
    setCompilerOptions(savedCompilerOptions)
  }, [savedCompilerOptions])

  const styles = useMemo(() => getStyles(theme), [theme])
  const textFieldStyles = useMemo(() => createTextFieldStyles(theme, isDisabled), [theme, isDisabled])
  const clearButtonStyles = useMemo(() => createClearButtonStyles(theme), [theme])

  const saveCompilerOptions = useCallback(
    (nextOptions: string) => {
      dispatch(
        newRunTargetChangeDispatcher({
          ...runTarget,
          opts: {
            ...runTarget.opts,
            compilerOptions: nextOptions,
          },
        }),
      )
    },
    [dispatch, runTarget],
  )

  const handleClear = useCallback(() => {
    setCompilerOptions('')
    saveCompilerOptions('')
  }, [saveCompilerOptions])

  if (!isWasmMode) {
    return null
  }

  return (
    <Stack className={styles.root}>
      <Stack horizontal verticalAlign="center" tokens={{ childrenGap: '.5rem' }} className={styles.row}>
        <Text variant="small" className={styles.label}>
          Compiler options
        </Text>
        <div className={styles.field}>
          <TextField
            ariaLabel="Compiler options"
            value={compilerOptions}
            disabled={isDisabled}
            styles={textFieldStyles}
            placeholder={`-gcflags='-N -l'`}
            onChange={(_, value) => setCompilerOptions(value ?? '')}
            onBlur={() => saveCompilerOptions(compilerOptions)}
          />
          {compilerOptions.length > 0 ? (
            <IconButton
              title="Clear compiler options"
              ariaLabel="Clear compiler options"
              disabled={isDisabled}
              iconProps={{ iconName: 'Cancel' }}
              styles={clearButtonStyles}
              onClick={handleClear}
            />
          ) : null}
        </div>
      </Stack>
    </Stack>
  )
}
