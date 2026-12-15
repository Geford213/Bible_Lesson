import { spawnSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import { dirname, resolve } from 'node:path'

const webRoot = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const composeFile = fileURLToPath(new URL('./compose.yml', import.meta.url))
const project = `telegram-miniapp-e2e-${process.pid}`

process.env.E2E_TEST_BOT_TOKEN = '123456789:PLAYWRIGHT_E2E_ONLY_TOKEN'
process.env.E2E_TEST_REDIS_PASSWORD = 'e2e_redis_password'
process.env.E2E_COMPOSE_PROJECT = project
process.env.E2E_COMPOSE_FILE = composeFile

function compose(args) {
  const result = spawnSync(
    'docker',
    ['compose', '--project-name', project, '--file', composeFile, ...args],
    {
      cwd: webRoot,
      env: process.env,
      stdio: 'inherit',
    },
  )

  if (result.error) throw result.error
  if (result.status !== 0) {
    throw new Error(`docker compose ${args.join(' ')} failed with exit code ${result.status ?? 'unknown'}`)
  }
}

function runPlaywright() {
  const cli = resolve(webRoot, 'node_modules', '@playwright', 'test', 'cli.js')
  const config = resolve(webRoot, 'playwright.config.ts')
  const result = spawnSync(process.execPath, [cli, 'test', '--config', config], {
    cwd: webRoot,
    env: process.env,
    stdio: 'inherit',
  })

  if (result.error) throw result.error
  if (result.status !== 0) {
    throw new Error(`Playwright exited with code ${result.status ?? 'unknown'}`)
  }
}

let failed = false
try {
  // Wait only on long-running services. Migration/bootstrap containers are one-shot
  // jobs and must finish successfully before proceeding, not remain "healthy".
  compose([
    'up', '--detach', '--build', '--wait', '--wait-timeout', '180',
    'postgres', 'redis',
  ])
  // This one-shot migration command also runs the database-role bootstrap dependency.
  // Keep the bootstrap completion container so backend startup can verify success.
  compose(['run', '--build', '--rm', 'migrate'])

  // Run real Mini App HTTP/session tests against the isolated Redis instance.
  compose(['run', '--build', '--rm', 'go-tests'])

  compose([
    'up', '--detach', '--build', '--wait', '--wait-timeout', '180',
    'backend',
  ])

  compose([
    'exec', '-T', 'postgres',
    'sh', '-ec',
    'PGPASSWORD="$POSTGRES_PASSWORD" psql --no-psqlrc --set=ON_ERROR_STOP=1 \
      --username="$POSTGRES_USER" --dbname="$POSTGRES_DB" --file=/fixtures/seed.sql',
  ])

  runPlaywright()
} catch (error) {
  failed = true
  console.error(error instanceof Error ? error.message : error)
} finally {
  try {
    compose(['down', '--volumes', '--remove-orphans'])
  } catch (error) {
    failed = true
    console.error('Failed to remove the isolated E2E services:', error)
  }
}

if (failed) process.exitCode = 1
