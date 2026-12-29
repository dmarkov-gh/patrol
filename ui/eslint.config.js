import js from '@eslint/js'
import { defineConfig, globalIgnores } from 'eslint/config'
import prettier from 'eslint-config-prettier/flat'
import checkFile from 'eslint-plugin-check-file'
import { createNodeResolver, importX } from 'eslint-plugin-import-x'
import jsxA11y from 'eslint-plugin-jsx-a11y-x'
import eslintReact from '@eslint-react/eslint-plugin'
import stylistic from '@stylistic/eslint-plugin'
import reactHooks from 'eslint-plugin-react-hooks'
import globals from 'globals'
import tseslint from 'typescript-eslint'

import { CLAMP_SELECTORS } from './eslint-clamp.js'
import { cyclePlugin } from './eslint-cycle.js'
import { TEXT_SIZE_SELECTORS } from './eslint-text-size.js'
import { featureZones, needsOfManifest, outsideZones } from './eslint-zones.js'

const VIEWPORT_VARIANT = String.raw`/(^|[\s:])((max-)?(sm|md|lg|xl|2xl)|(min|max)-\[[^\]]+\]):/`
const VIEWPORT_MESSAGE =
  'Viewport variant: use a container variant (@3xl: for md, @5xl: for lg, @7xl: for xl, @max-[…]:).'

const FEATURES_DIR = 'src/features'

export default defineConfig([
  globalIgnores(['node_modules/', 'src/api/']),
  {
    files: ['**/*.{ts,tsx}'],
    extends: [js.configs.recommended, tseslint.configs.recommended],
    plugins: { 'import-x': importX },
    // Rules that need types run in oxlint (.oxlintrc.json).
    languageOptions: { globals: globals.browser },
    settings: { 'import-x/resolver-next': [createNodeResolver({ extensions: ['.ts', '.tsx', '.js', '.json'] })] },
    rules: {
      '@typescript-eslint/no-explicit-any': 'error',
      '@typescript-eslint/no-unused-vars': [
        'error',
        { argsIgnorePattern: '^_', ignoreRestSiblings: true, caughtErrors: 'none' },
      ],
      '@typescript-eslint/no-unused-expressions': ['error', { allowTernary: true }],
      '@typescript-eslint/consistent-type-definitions': ['error', 'type'],
      '@typescript-eslint/no-non-null-assertion': 'error',
      '@typescript-eslint/consistent-type-assertions': ['error', { assertionStyle: 'never' }],
      'no-restricted-syntax': [
        'error',
        { selector: 'ExportAllDeclaration', message: 'Named re-exports only, no `export *`.' },
        { selector: 'ExportDefaultDeclaration', message: 'Named exports only, no default export.' },
        { selector: `Literal[value=${VIEWPORT_VARIANT}]`, message: VIEWPORT_MESSAGE },
        { selector: `TemplateElement[value.raw=${VIEWPORT_VARIANT}]`, message: VIEWPORT_MESSAGE },
        ...CLAMP_SELECTORS,
        ...TEXT_SIZE_SELECTORS,
      ],
      'no-restricted-imports': [
        'error',
        { paths: [{ name: 'react', importNames: ['default'], message: 'Import the named members.' }] },
      ],
      'import-x/order': [
        'error',
        {
          groups: [['external', 'builtin'], 'internal', ['index', 'sibling', 'parent'], 'object', 'type'],
          pathGroups: [{ pattern: 'react', group: 'external', position: 'before' }],
          'newlines-between': 'always',
        },
      ],
      'import-x/newline-after-import': ['error', { count: 1 }],
      'import-x/no-unassigned-import': [
        'error',
        { allow: ['**/*.css', '**/commit-trail-install', '**/lib/credential'] },
      ],
    },
  },
  {
    files: ['src/**/*.tsx'],
    plugins: { '@eslint-react': eslintReact, '@stylistic': stylistic },
    rules: {
      '@eslint-react/no-missing-key': 'error',
      '@eslint-react/no-duplicate-key': 'error',
      '@eslint-react/jsx-no-comment-textnodes': 'error',
      '@eslint-react/dom-no-unsafe-target-blank': 'error',
      '@eslint-react/jsx-no-children-prop': 'error',
      '@eslint-react/dom-no-dangerously-set-innerhtml-with-children': 'error',
      '@eslint-react/no-component-will-mount': 'error',
      '@eslint-react/no-component-will-receive-props': 'error',
      '@eslint-react/no-component-will-update': 'error',
      '@eslint-react/no-create-ref': 'error',
      '@eslint-react/no-forward-ref': 'error',
      '@eslint-react/no-direct-mutation-state': 'error',
      '@eslint-react/dom-no-render': 'error',
      '@eslint-react/dom-no-render-return-value': 'error',
      '@eslint-react/dom-no-hydrate': 'error',
      '@eslint-react/dom-no-find-dom-node': 'error',
      '@eslint-react/dom-no-unknown-property': 'error',
      '@stylistic/jsx-curly-brace-presence': ['error', { props: 'never', children: 'never' }],
    },
  },
  {
    files: ['src/**/*.{ts,tsx}'],
    plugins: { 'react-hooks': reactHooks },
    // Only these two are missing in oxlint; annotation mode stops React Compiler compiling every function for them.
    rules: {
      'react-hooks/config': ['error', { compilationMode: 'annotation' }],
      'react-hooks/gating': ['error', { compilationMode: 'annotation' }],
    },
    linterOptions: { reportUnusedDisableDirectives: 'off' },
  },
  {
    files: ['src/**/*.{ts,tsx}'],
    plugins: { 'check-file': checkFile },
    rules: {
      'no-nested-ternary': 'error',
      'check-file/filename-naming-convention': ['error', { 'src/**/*.{ts,tsx}': 'KEBAB_CASE' }],
    },
  },
  {
    files: ['src/**/*.{ts,tsx}'],
    plugins: { patrol: cyclePlugin },
    rules: { 'patrol/no-cycle-load-read': 'error' },
  },
  {
    files: ['src/**/*.test.{ts,tsx}'],
    rules: { 'check-file/filename-naming-convention': 'off' },
  },
  {
    files: ['src/**/*.tsx'],
    extends: [jsxA11y.configs.recommended],
    rules: { 'jsx-a11y-x/no-autofocus': 'error' },
  },
  {
    files: [`${FEATURES_DIR}/**/*.{ts,tsx}`],
    rules: {
      'import-x/no-restricted-paths': [
        'error',
        { basePath: import.meta.dirname, zones: featureZones(needsOfManifest()) },
      ],
    },
  },
  {
    files: ['src/**/*.{ts,tsx}'],
    ignores: [`${FEATURES_DIR}/**`],
    rules: {
      'import-x/no-restricted-paths': ['error', { basePath: import.meta.dirname, zones: outsideZones() }],
    },
  },
  {
    files: ['vite.config.ts'],
    languageOptions: { globals: globals.node },
    rules: { 'no-restricted-syntax': 'off' },
  },
  prettier,
])
