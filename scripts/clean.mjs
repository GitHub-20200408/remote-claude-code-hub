import { rm } from 'node:fs/promises'

await Promise.all(
  ['frontend/dist', 'frontend/dev-dist', 'control-plane/bin', 'runtime-agent/bin'].map((path) =>
    rm(path, { recursive: true, force: true }),
  ),
)
