#!/usr/bin/env node
// Explain why a release run failed, including jobs that never got a runner and so have no log
// (TS-06.R44). It reports only: the job results still decide whether a release can publish.
import { execFileSync } from 'node:child_process';
import { appendFileSync } from 'node:fs';

const [runID, requestedAttempt] = process.argv.slice(2);
if (!/^\d+$/.test(runID ?? '') || (requestedAttempt !== undefined && !/^[1-9]\d*$/.test(requestedAttempt))) {
  console.error('usage: node scripts/release-diagnostics.mjs <run-id> [attempt]');
  process.exit(2);
}
const repo = `repos/${process.env.GITHUB_REPOSITORY || 'AsaphNoam/Chuck'}`;
const api = (path) => JSON.parse(execFileSync('gh', ['api', `${repo}/${path}`],
  { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }));
const oneLine = (text) => String(text ?? '').replace(/\s+/g, ' ').trim();
const failureText = (error) => oneLine(error.stderr || error.message);
// GitHub's workflow command escaping; property values also escape their separators.
const escapeData = (text) => text.replace(/%/g, '%25').replace(/\r/g, '%0D').replace(/\n/g, '%0A');
const escapeProperty = (text) => escapeData(text).replace(/:/g, '%3A').replace(/,/g, '%2C');

function describe(job) {
  let annotations = [];
  let annotationError = '';
  try {
    annotations = api(`check-runs/${job.id}/annotations?per_page=100`);
  } catch (error) {
    annotationError = failureText(error);
  }
  const started = Boolean(job.runner_id) || (job.steps ?? []).length > 0;
  const failedSteps = (job.steps ?? [])
    .filter((step) => !['success', 'skipped', 'neutral', null].includes(step.conclusion))
    .map((step) => `"${oneLine(step.name)}" (${step.conclusion})`);
  let reason;
  if (!started && annotations.some((a) => /not acquired by Runner/i.test(a.message ?? ''))) {
    reason = 'GitHub did not provide a runner, so no steps ran and there is no log. Rerun the failed jobs when capacity returns.';
  } else if (!started) {
    reason = 'The job ended before any step ran, so there is no log.';
  } else if (failedSteps.length) {
    reason = `Failed in step ${failedSteps.join(', ')}. The job log has the details.`;
  } else {
    reason = 'The job started, but GitHub names no failed step. Check the job log.';
  }
  return {
    name: oneLine(job.name), conclusion: job.conclusion, url: job.html_url, reason,
    notes: annotationError
      ? [`Annotations could not be read: ${annotationError}`]
      : annotations.map((a) => `GitHub ${a.annotation_level}: ${oneLine(a.message)}`),
  };
}

try {
  const attempt = requestedAttempt ?? api(`actions/runs/${runID}`).run_attempt;
  const { jobs, total_count: total } = api(`actions/runs/${runID}/attempts/${attempt}/jobs?per_page=100`);
  if (total > jobs.length) throw new Error(`read only ${jobs.length} of ${total} jobs`);
  // A null conclusion is a job still running, which includes this one inside the workflow.
  const failed = jobs.filter((job) => !['success', 'skipped', 'neutral', null].includes(job.conclusion)).map(describe);
  const lines = [`## Release run ${runID}, attempt ${attempt}`, ''];
  if (!failed.length) lines.push('No failed jobs.');
  for (const job of failed) {
    lines.push(`### ${job.name}: ${job.conclusion}`, '', job.reason, '', `Job: ${job.url}`, '');
    if (job.notes.length) lines.push(...job.notes.map((note) => `- ${note}`), '');
  }
  const report = `${lines.join('\n').trimEnd()}\n`;
  process.stdout.write(report);
  if (process.env.GITHUB_STEP_SUMMARY) appendFileSync(process.env.GITHUB_STEP_SUMMARY, report);
  if (process.env.GITHUB_ACTIONS === 'true') {
    for (const job of failed) {
      console.log(`::error title=${escapeProperty(`${job.name}: ${job.conclusion}`)}::${escapeData(`${job.reason} ${job.url}`)}`);
    }
  }
} catch (error) {
  console.error(`release diagnostics: could not read run ${runID}: ${failureText(error)}`);
  process.exit(1);
}
