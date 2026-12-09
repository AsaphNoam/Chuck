# Chuck website

A buildless, standalone product page. From this directory run:

```sh
python3 -m http.server 4321 --bind 127.0.0.1
```

Open http://127.0.0.1:4321. Deploy this directory to any static host; no build or server-side dependencies are needed. Google Fonts is optional; system sans-serif fallbacks work offline.

The walkthrough recreates Chuck's light UI as HTML, using the README screenshots as references. Conversations are illustrative examples based on the README demo project. No live agents or product APIs are used. Text and installation guidance are grounded in the root README.

The page covers every README capability: named agents with live status and streaming chat, Chucky, reusable goal-based pipelines, Think Tank verdicts, live backend/model switching with retained history, contextual annotations and agent handoffs, paired-phone access, session search/resume, worktrees, embedded Claude Code terminal, CLI control, installation, updates/rollback, and local safety/privacy boundaries. Resource links point to the existing project documentation.

The marketing copy follows the human-authored “Got a task? Chuck some agents at it.” draft. Open Items Board is explicitly labeled Coming soon; it is not part of the working demo. Installation details retain the provider sign-in prerequisite and unsigned-release guidance.

The six chapters follow one error-tracker project inside a sticky Chuck interface:

1. A user prompt types into the composer, is sent, and gets a streamed plan from Chucky. The user gives the plan a go-ahead.
2. Think Tank participants contribute competing proposals and rebuttals. A judge writes the final synthesis.
3. A pipeline carries the goal through design, implementation, review, and a deploy approval gate.
4. An implementer reports a raw-header storage mistake. A sentence is selected, annotated, and sent with its context to the code reviewer; the reviewer's conversation receives the quote and responds.
5. A quota limit leads to a backend switch from Claude to Codex. The next instruction and reply use the same conversation history.
6. A paired phone receives a permission request. After approval, the agent reports a successful staging deploy.

Scroll position controls actual DOM text and state: drafts, sent messages, streamed replies, selection, sidebar fields, runtime menu, and permission state. Scrolling backward reverses the same sequence. There are no decorative looping animations. The interface controls inside the demo are part of the replay; the page's chapter navigation and Back/Next moment buttons control the presentation.

New message bubbles fade in over 240 ms when they arrive. Their arrival time persists through streamed text updates, so existing history stays visible without repeated fades. Reduced motion and Show complete steps disable these fades. The progress bar beneath the current moment's caption shows progress through that moment and resets at the next caption.

Use the six chapter buttons to jump directly, or Back/Next moment to step through using the keyboard. Show complete steps and OS reduced-motion preferences show settled chapter states. A full linear transcript is available below the walkthrough. The install control copies commands only; it never executes them.
