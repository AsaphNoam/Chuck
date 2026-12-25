// Runs the real command against responses GitHub returned for the v0.31.0 release runs.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { chmodSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { delimiter, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import test from 'node:test';

const command = fileURLToPath(new URL('./release-diagnostics.mjs', import.meta.url));
const captured = JSON.parse(readFileSync(new URL('./testdata/release-runs.json', import.meta.url), 'utf8'));
const jobURL = (run, job) => `https://github.com/AsaphNoam/Chuck/actions/runs/${run}/job/${job}`;

function diagnose(t, args, { responses = captured, env = {} } = {}) {
  const root = mkdtempSync(join(tmpdir(), 'chuck-release-diagnostics-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  writeFileSync(join(root, 'responses.json'), JSON.stringify(responses));
  writeFileSync(join(root, 'gh'), `#!${process.execPath}
const responses = JSON.parse(require('node:fs').readFileSync(__dirname + '/responses.json', 'utf8'));
const path = process.argv[3].replace('repos/AsaphNoam/Chuck/', '');
if (process.argv[2] !== 'api' || !(path in responses)) { console.error('gh: Not Found (HTTP 404)'); process.exit(1); }
process.stdout.write(JSON.stringify(responses[path]));
`);
  chmodSync(join(root, 'gh'), 0o755);
  const summary = join(root, 'summary.md');
  writeFileSync(summary, '');
  const result = spawnSync(process.execPath, [command, ...args], {
    encoding: 'utf8',
    env: { PATH: `${root}${delimiter}${process.env.PATH}`, GITHUB_STEP_SUMMARY: summary, ...env },
  });
  return { ...result, summary: readFileSync(summary, 'utf8') };
}

for (const [attempt, job] of [['1', 159683343287], ['2', 159690949018], ['3', 159698272028]]) {
  test(`attempt ${attempt} reports the missing Mac runner and links the job`, (t) => {
    const { status, stdout, summary } = diagnose(t, ['51659001273', attempt], { env: { GITHUB_ACTIONS: 'true' } });
    assert.equal(status, 0);
    assert.match(summary, /### assemble-mac: cancelled/);
    assert.match(summary, /GitHub did not provide a runner/);
    assert.match(summary, /capacity constraints/);
    assert.ok(summary.includes(jobURL(51659001273, job)));
    assert.equal(summary.match(/^###/gm).length, 1, 'successful and skipped jobs are not failures');
    const errors = stdout.split('\n').filter((line) => line.startsWith('::error'));
    assert.equal(errors.length, 1);
    assert.match(errors[0], /^::error title=assemble-mac%3A cancelled::GitHub did not provide a runner/);
    assert.ok(errors[0].endsWith(jobURL(51659001273, job)));
  });
}

test('an executed gate failure names its step, not a runner problem', (t) => {
  const { status, stdout, summary } = diagnose(t, ['51638905730', '1']);
  assert.equal(status, 0);
  assert.equal(stdout, summary);
  assert.match(summary, /Failed in step "Verify architectural review and finding closure" \(failure\)/);
  assert.match(summary, /Process completed with exit code 1/);
  assert.ok(summary.includes(jobURL(51638905730, 159616416352)));
  // This job also carries GitHub's capacity notice, which must not decide the reason.
  assert.match(summary, /capacity constraints/);
  assert.doesNotMatch(summary, /did not provide a runner/);
});

test('the latest attempt is the default and can have no failures', (t) => {
  const { status, summary } = diagnose(t, ['51659001273']);
  assert.equal(status, 0);
  assert.match(summary, /attempt 6\n\nNo failed jobs\./);
});

test('a job cancelled in the queue is not called a runner failure', (t) => {
  const responses = { ...captured, 'check-runs/159683343287/annotations?per_page=100': [] };
  const { summary } = diagnose(t, ['51659001273', '1'], { responses });
  assert.match(summary, /ended before any step ran/);
  assert.doesNotMatch(summary, /did not provide a runner/);
});

test('unreadable annotations are stated and the failed job is still linked', (t) => {
  const { 'check-runs/159683343287/annotations?per_page=100': _, ...responses } = captured;
  const { status, summary } = diagnose(t, ['51659001273', '1'], { responses });
  assert.equal(status, 0);
  assert.match(summary, /Annotations could not be read: .*404/);
  assert.ok(summary.includes(jobURL(51659001273, 159683343287)));
});

test('an unreadable run fails instead of reporting no failures', (t) => {
  const { status, stdout, stderr } = diagnose(t, ['1', '1']);
  assert.equal(status, 1);
  assert.equal(stdout, '');
  assert.match(stderr, /could not read run 1: .*404/);
});
