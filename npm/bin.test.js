'use strict'

const test = require('node:test')
const assert = require('node:assert/strict')
const { spawnSync } = require('child_process')
const fs = require('fs')
const os = require('os')
const path = require('path')
const crypto = require('crypto')
const { githubAsset } = require('./lib/platform')

function fixture(t) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'wt shim-'))
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }))
  for (const name of ['bin/wheretoken', 'install.js', 'lib/platform.js', 'package.json']) {
    fs.mkdirSync(path.dirname(path.join(dir, name)), { recursive: true })
    fs.copyFileSync(path.join(__dirname, name), path.join(dir, name))
  }
  return { dir, shim: path.join(dir, 'bin', 'wheretoken') }
}

test('a missing native binary cannot execute the actual npm launcher recursively', t => {
  const { shim } = fixture(t)
  // An empty PATH blocks a nested /usr/bin/env node in a regressed shim.
  const r = spawnSync(process.execPath, [shim, '--help'], { encoding: 'utf8', env: { ...process.env, PATH: '' } })
  assert.equal(r.status, 1, r.stderr)
  assert.match(r.stderr, /native binary not installed/)
})

function install(dir) {
  // Run the actual postinstall, replacing only its HTTPS transport with files.
  const script = `
    const { Readable } = require('stream')
    const fs = require('fs')
    const path = require('path')
    require('https').get = (url, options, cb) => {
      const file = path.basename(new URL(url).pathname)
      const exists = fs.existsSync(file)
      const response = Readable.from(exists ? [fs.readFileSync(file)] : [])
      response.statusCode = exists ? 200 : 404
      cb(response)
      return response
    }
    require('./install.js')
  `
  return spawnSync(process.execPath, ['-e', script], {
    cwd: dir, encoding: 'utf8', timeout: 10000,
    env: { ...process.env, WHERETOKEN_SKIP_DOWNLOAD: '0', TMPDIR: dir, TEMP: dir, TMP: dir },
  })
}

test('missing release assets fail installation', t => {
  const { dir } = fixture(t)
  const r = install(dir)
  assert.equal(r.status, 1, r.stderr)
  assert.match(r.stderr, /no GitHub release asset/)
})

for (const nested of [false, true]) {
  test('Unix postinstall preserves the launcher and forwards args, nested=' + nested, { skip: process.platform === 'win32' }, t => {
    const { dir, shim } = fixture(t)
    const before = fs.readFileSync(shim)
    const { name } = githubAsset({ platform: process.platform, arch: process.arch })
    const entry = nested ? 'release/wheretoken' : 'wheretoken'
    const archive = path.join(dir, name)
    fs.mkdirSync(path.dirname(path.join(dir, entry)), { recursive: true })
    fs.writeFileSync(path.join(dir, entry), '#!/bin/sh\necho "argc=$#, arg=$1"\nexit 7\n', { mode: 0o755 })
    const tar = spawnSync('tar', ['-czf', archive, entry], { cwd: dir })
    assert.equal(tar.status, 0)
    const hash = crypto.createHash('sha256').update(fs.readFileSync(archive)).digest('hex')
    fs.writeFileSync(path.join(dir, 'checksums.txt'), hash + '  ' + name + '\n')
    const r = install(dir)
    assert.equal(r.status, 0, r.stderr)
    assert.ok(before.equals(fs.readFileSync(shim)), 'launcher overwritten')
    const run = spawnSync(process.execPath, [shim, 'same arg'], {
      encoding: 'utf8', env: { ...process.env, PATH: '' },
    })
    assert.equal(run.status, 7, run.stderr)
    assert.equal(run.stdout.trim(), 'argc=1, arg=same arg')
  })
}
