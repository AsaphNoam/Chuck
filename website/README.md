# Chuck website

A buildless, standalone product page. From this directory run:

```sh
python3 -m http.server 4321 --bind 127.0.0.1
```

Open http://127.0.0.1:4321. Deploy this directory to any static host; no build or server-side dependencies are needed. Google Fonts is optional; system sans-serif fallbacks work offline. The page loads the Cloudflare Web Analytics beacon for cookieless visit counts on chuckit.dev; it reports nothing when the page is opened locally.

The walkthrough recreates Chuck's light UI as HTML, using the README screenshots as references. Conversations are illustrative examples based on the README demo project. No live agents or product APIs are used. Text and installation guidance are grounded in the root README.

The page covers every README capability: named agents with live status and streaming chat, Chucky, reusable goal-based pipelines, Think Tank verdicts, live backend/model switching with retained history, contextual annotations and agent handoffs, paired-phone access, session search/resume, worktrees, embedded Claude Code terminal, CLI control, installation, updates/rollback, and local safety/privacy boundaries. Resource links point to the existing project documentation.

The marketing copy follows the human-authored “Got a task? Chuck some agents at it.” draft. Open Items Board is listed with the other capabilities. The mark matches the current Chuck icon: three solid blocks and a tilted outlined square.

Provider copy includes Claude Code, Codex, and Google Antigravity CLI. The example Think Tank includes an Antigravity participant, and the runtime menu lists all three. Antigravity uses the operator's installed, signed-in `agy`, added in Settings → Backends; it is not bundled. The model-switch example remains a Claude-to-Codex handoff.

The six chapters follow one error-tracker project inside a sticky Chuck interface:

1. A user prompt types into the composer, is sent, and gets a streamed plan from Chucky. The user gives the plan a go-ahead.
2. Think Tank participants contribute competing proposals and rebuttals. A judge writes the final synthesis.
3. A pipeline carries the goal through design, implementation, review, and handoff. Its run overview, project checkout, standing owner, and numbered Durable stage work timeline follow the current pipeline UI.
4. An implementer reports a raw-header storage mistake. A sentence is selected, annotated, and sent with its context to the code reviewer; the reviewer's conversation receives the quote and responds.
5. A quota limit leads to a backend switch from Claude to Codex. The next instruction and reply use the same conversation history.
6. A paired phone shows the dashboard agent's conversation. A release-breakdown instruction types into the composer, is sent, and receives a streamed reply.

Scroll position controls actual DOM text and state: drafts, sent messages, streamed replies, selection, sidebar fields, runtime menu, and pipeline stages. Scrolling backward reverses the same sequence. There are no decorative looping animations. The interface controls inside the demo are part of the replay; the page's chapter navigation and Back/Next moment buttons control the presentation.

New message bubbles fade in over 240 ms when they arrive. Their arrival time persists through streamed text updates, so existing history stays visible without repeated fades. Reduced motion and Show complete steps disable these fades. The progress bar beneath the chapter description shows progress through the current moment and resets at the next one.

At widths up to 800px the scroll-driven walkthrough is not shown or rendered. The installation section and the Get Chuck link are also hidden on phones. The first five chapters appear as static sections with their full descriptions and a compact card each: the request and Chucky's three-agent plan; a Think Tank exchange where the ingest skeptic's pushback changes the storage direction before the judge's verdict; the four pipeline stages; the highlighted line with its annotation to the code reviewer; and the Claude-to-Codex switch in the same conversation. The phone chapter's copy appears instead as the first item in the capabilities list, without an illustration. Links to the walkthrough go to these sections on phones. Desktop keeps the walkthrough unchanged.

Use the six chapter buttons to jump directly, or Back/Next moment to step through using the keyboard. Show complete steps and OS reduced-motion preferences show settled chapter states; in that mode Back/Next section move by chapter, and Next on the last chapter continues to the following section. The install control copies commands only; it never executes them.
