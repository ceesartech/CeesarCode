import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('../', import.meta.url))

function runJust(args, overrides = {}) {
  const result = spawnSync('just', args, {
    cwd: root,
    env: { ...process.env, ...overrides },
    encoding: 'utf8',
    timeout: 5000
  })
  if (result.error) throw result.error
  return result
}

function dryRun(target, overrides = {}) {
  const result = runJust(['--dry-run', target], overrides)
  assert.equal(result.status, 0, result.stderr)
  return result.stderr
}

test('start-practice pins the keyless base stack and waits before printing the loopback URL', () => {
  const output = dryRun('start-practice', {
    CQ_PUBLISH: '0.0.0.0:9000',
    CQ_INTERVIEWER_TOKEN: 'example-not-a-secret',
    CQ_TLS_CERT: '/dummy-cert',
    CQ_TLS_KEY: '/dummy-key',
    CQ_BEHIND_TLS_PROXY: '1',
    GEMINI_API_KEY: 'example-gemini',
    OPENAI_API_KEY: 'example-openai',
    OPENROUTER_API_KEY: 'example-openrouter',
    CLOUDFLARE_API_TOKEN: 'example-cloudflare',
    TAVILY_API_KEY: 'example-tavily',
    COMPOSE_FILE: 'docker-compose.local-https.yml',
    COMPOSE_PROFILES: 'example-profile'
  })
  assert.match(output, /docker build -f config\/Dockerfile\.sandbox/)
  const up = output.replace(/\\\n/g, '').split('\n').find(line => line.includes(' compose ') && line.includes(' up '))
  assert.match(up ?? '', /--env-file \/dev\/null -f docker-compose\.yml up --build --wait --wait-timeout \d+$/)
  for (const setting of [
    'CQ_PUBLISH=127.0.0.1:8080', 'CQ_INTERVIEWER_TOKEN=', 'CQ_TLS_CERT=', 'CQ_TLS_KEY=', 'CQ_BEHIND_TLS_PROXY=',
    'COMPOSE_PROFILES=', 'GEMINI_API_KEY=', 'OPENAI_API_KEY=', 'OPENROUTER_API_KEY=', 'CLOUDFLARE_API_TOKEN=',
    'CLOUDFLARE_ACCOUNT_ID=', 'TAVILY_API_KEY=', 'CQ_DISABLE_TEMPORARY_LLM_KEYS=1'
  ]) {
    assert.ok(up.split(/\s+/).includes(setting), `practice must explicitly set ${setting}`)
  }
  assert.doesNotMatch(output, /localhost:8080|docker-compose\.local-https\.yml|example-/)
  assert.ok(output.lastIndexOf('http://127.0.0.1:8080') > output.lastIndexOf('--wait-timeout'))
})

function fakeDocker(t) {
  const bin = mkdtempSync(join(tmpdir(), 'cq-practice-test-'))
  t.after(() => rmSync(bin, { recursive: true, force: true }))
  writeFileSync(join(bin, 'docker'), `#!/bin/sh
if [ "$1" = version ] && [ "$2" = --format ]; then
  printf '%s\\n' "$TEST_DOCKER_VERSION"
else
  printf 'DOCKER %s\\n' "$*"
  if [ "$1" = compose ]; then
    printf 'TLS dir: %s\\n' "$CQ_LOCAL_TLS_DIR"
    exit "$TEST_COMPOSE_EXIT"
  fi
fi
`, { mode: 0o700 })
  return { PATH: `${bin}:${process.env.PATH}`, TEST_COMPOSE_EXIT: '0', CQ_LOCAL_TLS_DIR: '' }
}

test('start-practice rejects a Docker Engine without localhost publication isolation before building', (t) => {
  const env = fakeDocker(t)
  const start = (version, composeExit = '0', options = []) => runJust([...options, 'start-practice'], {
    ...env,
    TEST_DOCKER_VERSION: version,
    TEST_COMPOSE_EXIT: composeExit
  })
  for (const [version, options] of [['27.5.1', []], ['', []], ['27.5.1', ['--no-deps']]]) {
    const old = start(version, '0', options)
    assert.equal(old.status, 1, old.stderr)
    assert.match(old.stderr, /Docker Engine 28/)
    assert.doesNotMatch(old.stdout, /DOCKER build|DOCKER compose|practice is ready/)
  }
  const supported = start('28.0.0+vendor')
  assert.equal(supported.status, 0, supported.stderr)
  assert.match(supported.stdout, /DOCKER build .+\n[\s\S]*DOCKER compose .+--wait/)
  assert.match(supported.stdout, /practice is ready at http:\/\/127\.0\.0\.1:8080/)

  const unhealthy = start('28.0.0', '1')
  assert.equal(unhealthy.status, 1, unhealthy.stderr)
  assert.match(unhealthy.stdout, /DOCKER compose .+--wait/)
  assert.doesNotMatch(unhealthy.stdout, /practice is ready/)
})

test('setup-code requires stdout to be a terminal', (t) => {
  const nonTerminal = runJust(['setup-code'], fakeDocker(t))
  assert.equal(nonTerminal.status, 1, nonTerminal.stderr)
  assert.match(nonTerminal.stderr, /Run just setup-code in a local terminal/)
  assert.doesNotMatch(nonTerminal.stdout, /DOCKER compose/)
})

test('just start still selects the HTTPS pairing overlay', () => {
  const output = dryRun('start')
  assert.match(output, /scripts\/local-tls\.sh/)
  assert.match(output, /CQ_PUBLISH=127\.0\.0\.1:8443 .* -f docker-compose\.yml -f docker-compose\.local-https\.yml up/)
  assert.doesNotMatch(output, /--env-file \/dev\/null/)
})

test('non-TLS tasks do not require HOME and TLS overrides preserve spaces and apostrophes', (t) => {
  const env = { ...fakeDocker(t), HOME: undefined, LOCAL_TLS_DIR: undefined }
  const result = runJust(['--dry-run', 'verify'], env)
  assert.equal(result.status, 0, result.stderr)
  assert.match(result.stderr, /cargo fmt --check/)

  const noTls = runJust(['logs-local-https'], env)
  assert.equal(noTls.status, 1, noTls.stderr)
  assert.match(noTls.stderr, /Set LOCAL_TLS_DIR or HOME/)
  assert.doesNotMatch(noTls.stdout, /DOCKER compose/)

  const dir = "/tmp/TLS sample's folder"
  for (const result of [
    runJust(['logs-local-https'], { ...env, LOCAL_TLS_DIR: dir }),
    runJust(['--set', 'local_tls_dir', dir, 'logs-local-https'], env)
  ]) {
    assert.equal(result.status, 0, result.stderr)
    assert.ok(result.stdout.includes(`TLS dir: ${dir}\n`), result.stdout)
  }
})

test('common image builds select tool archives for the target architecture', () => {
  const image = readFileSync(new URL('../config/Dockerfile', import.meta.url), 'utf8')
  const sandbox = readFileSync(new URL('../config/Dockerfile.sandbox', import.meta.url), 'utf8')
  assert.match(image, /ARG TARGETARCH\b/)
  assert.match(image, /amd64\) docker_arch=x86_64/)
  assert.match(image, /arm64\) docker_arch=aarch64/)
  assert.match(image, /stable\/\$\{docker_arch\}\/docker-/)
  assert.match(sandbox, /ARG TARGETARCH\b/)
  assert.match(sandbox, /go\$\{GO_VERSION\}\.linux-\$\{TARGETARCH\}\.tar\.gz/)
})
