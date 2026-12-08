const steps = [...document.querySelectorAll('[data-step]')];
const scenes = [...document.querySelectorAll('[data-scene]')];
const links = [...document.querySelectorAll('.scene-nav a')];
const labels = ['CHUCKY / THE STARTING POINT', 'PIPELINES / KEEP IT MOVING', 'THINK TANK / WORK THROUGH IT', 'MODELS / KEEP THE CONTEXT', 'ANNOTATIONS / PASS IT ON', 'PHONE / STAY IN THE LOOP'];
const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)');
let paused = reducedMotion.matches;
let current = -1;
let scheduled = false;
const toggle = document.querySelector('#motion-toggle');
function setPaused(value) {
  paused = value;
  document.body.classList.toggle('motion-paused', paused);
  toggle.textContent = paused ? 'Enable motion' : 'Pause motion';
  toggle.setAttribute('aria-pressed', String(paused));
  requestUpdate();
}
function update() {
  scheduled = false;
  const mobile = window.innerWidth <= 700;
  const stage = document.querySelector('.tour-stage').getBoundingClientRect();
  const target = mobile ? stage.bottom + (window.innerHeight - stage.bottom) * .5 : window.innerHeight * .5;
  let nearest = 0;
  let distance = Infinity;
  steps.forEach((step, index) => {
    const bounds = step.getBoundingClientRect();
    const delta = Math.abs(bounds.top + bounds.height * .5 - target);
    if (delta < distance) { distance = delta; nearest = index; }
  });
  if (nearest !== current) {
    current = nearest;
    scenes.forEach((scene, index) => {
      scene.classList.toggle('active', index === current);
      scene.setAttribute('aria-hidden', String(index !== current));
    });
    links.forEach((link, index) => index === current ? link.setAttribute('aria-current', 'step') : link.removeAttribute('aria-current'));
    document.querySelector('#scene-label').textContent = labels[current];
    document.querySelector('#scene-count').textContent = `${String(current + 1).padStart(2, '0')} / 06`;
  }
  const bounds = steps[current].getBoundingClientRect();
  const progress = Math.max(0, Math.min(1, (target - bounds.top) / bounds.height));
  // Each chapter has its own short action, scrubbed directly by scroll position.
  const action = paused ? 1 : Math.max(0, Math.min(1, (progress - .2) / .6));
  scenes[current].style.setProperty('--p', action.toFixed(3));
  scenes[current].dataset.phase = action < .35 ? 'before' : action < .7 ? 'during' : 'after';
  if (current === 1) {
    const stageIndex = Math.min(3, Math.floor(action * 4));
    document.querySelectorAll('.pipeline-track span').forEach((item, index) => item.classList.toggle('complete', index <= stageIndex));
    document.querySelector('.pipeline-float .result').textContent = action > .85 ? 'Goal reached. Handoff complete.' : ['Designing the approach…', 'Implementing the plan…', 'Reviewing the work…', 'Preparing the handoff…'][stageIndex];
  }
  if (current === 4) document.querySelector('.recipient b').textContent = action > .7 ? 'Sent with context ✓' : 'Context attached ✓';
  if (current === 5) {
    document.querySelector('.approval b').textContent = action > .65 ? 'Approved. Work can continue.' : 'Deploy needs your permission.';
    document.querySelector('.approval-icon').textContent = action > .65 ? '✓' : '?';
  }
  const hero = document.querySelector('.hero-product');
  if (!paused && !reducedMotion.matches) {
    const heroProgress = Math.max(0, Math.min(1, window.scrollY / window.innerHeight));
    hero.style.transform = `perspective(1600px) rotateX(${(1 - heroProgress) * 3}deg)`;
  } else { hero.style.transform = 'none'; }
}
function requestUpdate() { if (!scheduled) { scheduled = true; requestAnimationFrame(update); } }
window.addEventListener('scroll', requestUpdate, { passive: true });
window.addEventListener('resize', requestUpdate);
reducedMotion.addEventListener('change', event => setPaused(event.matches));
toggle.addEventListener('click', () => setPaused(!paused));
setPaused(paused);
document.querySelector('#copy-install').addEventListener('click', async () => {
  const status = document.querySelector('#copy-status');
  try {
    await navigator.clipboard.writeText(document.querySelector('#install-command').textContent.trim());
    status.textContent = 'Copied. Paste both commands into your terminal.';
    document.querySelector('#copy-install').textContent = 'Copied ✓';
  } catch {
    status.textContent = 'Select the two commands above and copy them manually.';
    const range = document.createRange();
    range.selectNodeContents(document.querySelector('#install-command'));
    const selection = window.getSelection();
    selection.removeAllRanges();
    selection.addRange(range);
  }
});
