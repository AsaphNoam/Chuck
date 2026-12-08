# Chuck website

A buildless, standalone product page. From this directory run:

```sh
python3 -m http.server 4321 --bind 127.0.0.1
```

Open http://127.0.0.1:4321. Deploy this directory to any static host; no build or server-side dependencies are needed. Google Fonts is optional; system sans-serif fallbacks work offline.

The feature tour uses the README screenshots, copied into `assets/`, with scroll-driven demonstration overlays. These are illustrative sequences, not live agents. Refresh the copies when the README screenshots change. Text and installation guidance are grounded in the root README.

The page covers every README capability: named agents with live status and streaming chat, Chucky, reusable goal-based pipelines, Think Tank verdicts, live backend/model switching with retained history, contextual annotations and agent handoffs, paired-phone access, session search/resume, worktrees, embedded Claude Code terminal, CLI control, installation, updates/rollback, and local safety/privacy boundaries. Resource links point to the existing project documentation.

The six chapters use one sticky screenshot stage. Scroll position selects the nearest chapter and scrubs its action: a response reveals, pipeline stages complete, a verdict appears, context transfers between models, a selection is sent to a reviewer, and a phone permission changes to approved. These sequences demonstrate capabilities; they do not execute product actions. Navigation links provide direct chapter access. Narrow screens place the stage above the chapter text.

Scroll or use the six progress links to change chapters. Pause motion and OS reduced-motion preferences preserve readable, settled demonstrations. The install control copies commands only; it never executes them.
