import { readFile } from 'node:fs/promises'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import Ajv2020 from 'ajv/dist/2020.js'
import addFormats from 'ajv-formats'

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const protocol = path.join(root, 'protocol')

async function readJSON(relativePath) {
  return JSON.parse(await readFile(path.join(protocol, relativePath), 'utf8'))
}

const schemaPaths = [
  'common/envelope.schema.json',
  'common/error.schema.json',
  'agent/register.schema.json',
  'agent/heartbeat.schema.json',
  'agent/registered.schema.json',
  'agent/heartbeat-ack.schema.json',
  'session/create.schema.json',
  'session/create-accepted.schema.json',
  'session/started.schema.json',
  'session/stop.schema.json',
  'session/stopped.schema.json',
  'session/restart.schema.json',
  'session/restart-accepted.schema.json',
  'session/delete.schema.json',
  'session/deleted.schema.json',
  'session/exited.schema.json',
  'session/list.schema.json',
  'session/list-result.schema.json',
  'terminal/attach.schema.json',
  'terminal/attached.schema.json',
  'terminal/resize.schema.json',
  'terminal/detach.schema.json',
  'workspace/validate.schema.json',
  'workspace/validate.result.schema.json',
  'workspace/list.schema.json',
  'workspace/list.result.schema.json',
]
const schemas = await Promise.all(schemaPaths.map(readJSON))
const ajv = new Ajv2020({ allErrors: true, strict: true })
addFormats(ajv)
ajv.addSchema(schemas)

const validCases = [
  ['common/envelope.schema.json', 'examples/envelope.json'],
  ['common/error.schema.json', 'examples/error.json'],
  ['agent/register.schema.json', 'examples/agent-register.json'],
  ['agent/heartbeat.schema.json', 'examples/agent-heartbeat.json'],
  ['agent/registered.schema.json', 'examples/agent-registered.json'],
  ['agent/heartbeat-ack.schema.json', 'examples/agent-heartbeat-ack.json'],
  ['session/create.schema.json', 'examples/session-create.json'],
  ['session/create-accepted.schema.json', 'examples/session-create-accepted.json'],
  ['session/started.schema.json', 'examples/session-started.json'],
  ['session/stop.schema.json', 'examples/session-stop.json'],
  ['session/stopped.schema.json', 'examples/session-stopped.json'],
  ['session/restart.schema.json', 'examples/session-restart.json'],
  ['session/restart-accepted.schema.json', 'examples/session-restart-accepted.json'],
  ['session/delete.schema.json', 'examples/session-delete.json'],
  ['session/deleted.schema.json', 'examples/session-deleted.json'],
  ['session/exited.schema.json', 'examples/session-exited.json'],
  ['session/list.schema.json', 'examples/session-list.json'],
  ['session/list-result.schema.json', 'examples/session-list-result.json'],
  ['terminal/attach.schema.json', 'examples/terminal-attach.json'],
  ['terminal/attached.schema.json', 'examples/terminal-attached.json'],
  ['terminal/resize.schema.json', 'examples/terminal-resize.json'],
  ['terminal/detach.schema.json', 'examples/terminal-detach.json'],
  ['workspace/validate.schema.json', 'examples/workspace-validate.json'],
  ['workspace/validate.result.schema.json', 'examples/workspace-validate-result.json'],
  ['workspace/list.schema.json', 'examples/workspace-list.json'],
  ['workspace/list.result.schema.json', 'examples/workspace-list-result.json'],
]
for (const [schemaPath, examplePath] of validCases) {
  const validate = ajv.getSchema(schemaPath)
  const valid = validate(await readJSON(examplePath))
  if (!valid) {
    throw new Error(`${examplePath} failed validation: ${ajv.errorsText(validate.errors)}`)
  }
}

const invalidCases = [
  ['common/envelope.schema.json', 'tests/invalid/envelope-missing-message-id.json'],
  ['agent/heartbeat.schema.json', 'tests/invalid/agent-heartbeat-negative-sessions.json'],
  ['agent/registered.schema.json', 'tests/invalid/agent-registered-not-accepted.json'],
  ['session/create.schema.json', 'tests/invalid/session-create-arbitrary-command.json'],
  ['terminal/resize.schema.json', 'tests/invalid/terminal-resize-zero.json'],
  ['workspace/validate.schema.json', 'tests/invalid/workspace-validate-missing-path.json'],
  ['workspace/list.result.schema.json', 'tests/invalid/workspace-list-result-missing-paths.json'],
]
for (const [schemaPath, fixturePath] of invalidCases) {
  const validate = ajv.getSchema(schemaPath)
  const valid = validate(await readJSON(fixturePath))
  if (valid) {
    throw new Error(`${fixturePath} unexpectedly passed validation`)
  }
}

console.log(
  `Protocol validation passed: ${schemas.length} schemas, ${validCases.length} valid examples, ${invalidCases.length} invalid fixtures.`,
)
