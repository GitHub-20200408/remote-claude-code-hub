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
