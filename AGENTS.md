# Repository Guidelines

## Project State

This workspace is currently empty. Before making substantive changes, inspect
the files that exist at that time and infer the active stack from the real
project structure rather than assuming one.

## Working Style

- Prefer small, scoped changes that match the existing project patterns.
- Use `rg` / `rg --files` first when searching the codebase.
- Do not overwrite user changes. If the worktree later becomes dirty, inspect
  relevant diffs before editing touched files.
- Validate changes with the closest available real command, such as tests,
  type checks, linters, smoke checks, or app/browser verification.

## Notes For Future Agents

- If a package manager, framework, or runtime appears later, follow the lockfile
  and existing scripts instead of introducing new tooling.
- Keep generated artifacts, local caches, and dependency folders out of commits
  unless the user explicitly asks for them.
