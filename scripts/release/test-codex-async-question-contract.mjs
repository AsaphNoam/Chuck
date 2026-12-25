#!/usr/bin/env node
// Contract test for Chuck's refusal of Codex ACP async questions (TS-04.R119).
// Codex sends them through the ordinary form capability. Chuck answers with a
// JSON-RPC error, which must reach no reply, steer, turn or notice; a decline
// or cancel, by contrast, becomes model feedback. Executes the bundle's own
// AsyncQuestionElicitations against a stubbed client; it does not start Codex.
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";

const runtime = path.resolve(process.argv[2] ?? path.dirname(fileURLToPath(import.meta.url)));
const source = await readFile(path.join(runtime, "node_modules/@agentclientprotocol/codex-acp/dist/index.js"), "utf8");
const between = (from, to, label) => {
    const start = source.indexOf(from);
    assert.ok(start > 0, `${label} start exists`);
    const end = source.indexOf(to, start);
    assert.ok(end > start, `${label} end exists`);
    return source.slice(start, end + to.length);
};
const elicitations = between("var AsyncQuestionElicitations = class {", "\n};\n", "AsyncQuestionElicitations");
const answerText = between("function asyncQuestionAnswerText(", "\n}\n", "asyncQuestionAnswerText");
const formQuestions = between("function formQuestions(", "\n}\n", "formQuestions");
const noteConstants = between("var USER_INPUT_NOTE_FIELD_SUFFIX", "\nfunction normalizeElicitationSchema", "note constants")
    .split("\nfunction normalizeElicitationSchema")[0];
const noteID = between("function userInputNoteFieldId(", "\n}\n", "userInputNoteFieldId");
const buildSchema = between("function buildUserInputSchema(", "\n}\n", "buildUserInputSchema");
const airConstants = source.slice(source.indexOf("var JETBRAINS_META_KEY ="), source.indexOf("function withAirMeta("));
const withAir = between("function withAirMeta(", "\n}\n", "withAirMeta");
const withAirMetadata = between("function withAirMetadata(", "\n}\n", "withAirMetadata");
const airClient = between("function isAirClient(", "\n}\n", "isAirClient");
const asRecord = between("function asRecord(value)", "\n}\n", "asRecord");
const buildUserInputSchema = new Function(
    `${noteConstants}\n${airConstants}\n${asRecord}\n${withAir}\n${withAirMetadata}\n${airClient}\n${noteID}\n${buildSchema}\nreturn buildUserInputSchema;`)();
const chuckCapabilities = { _meta: { jetbrains: { air: { version: 1 } } } };

const AsyncQuestionElicitations = new Function(
    "logger", "clientSupportsFormElicitation", "buildUserInputSchema", "userInputAnswers", "asyncQuestionItemId",
    "formatAsyncQuestionReply", "userInputAnswerText",
    `${answerText}\n${formQuestions}\n${elicitations}\nreturn AsyncQuestionElicitations;`,
)({ log() {}, error() {} }, () => true, buildUserInputSchema, () => ({}),
    (id, index) => `${id}:${index}`, (replies) => JSON.stringify(replies), () => "");

const settle = () => new Promise((resolve) => setTimeout(resolve, 20));
async function ask(reply) {
    const effects = { requests: [], replies: [], dropped: 0 };
    const client = {
        createElicitation: (request) => { effects.requests.push(request); return reply(); },
        sendReply: async (text, startTurnWhenIdle) => { effects.replies.push({ text, startTurnWhenIdle }); },
        reportDroppedAnswer: async () => { effects.dropped++; },
    };
    const questions = new AsyncQuestionElicitations("s1", chuckCapabilities, client);
    questions.handleNotification({ method: "item/completed", params: { threadId: "s1",
        item: { id: "msg_1", type: "agentMessage", delivery: "async", questions: [
            { title: "Which branch?", options: ["main"] },
            { title: "What should I search?", options: ["all"] },
            { title: "Any constraints?" },
        ] } } });
    await settle();
    return { effects, questions };
}

{ // Chuck's refusal: an RPC error reply leaves the conversation untouched.
    const refusal = Object.assign(new Error("Chuck does not support async questions"), { code: -32602 });
    const { effects, questions } = await ask(() => Promise.reject(refusal));
    assert.equal(effects.requests.length, 1, "one async form is sent");
    assert.deepEqual(effects.requests[0]._meta, { codex: { delivery: "async" } }, "the form carries the async marker Chuck reads");
    assert.equal(effects.requests[0].mode, "form", "async questions use the ordinary form mode");
    assert.deepEqual(effects.requests[0].requestedSchema, JSON.parse(await readFile(
        new URL("../../internal/runtime/testdata/codex-async-question-schema.json", import.meta.url), "utf8")));
    assert.equal(effects.replies.length, 0, "an error sends no reply, steer or turn");
    assert.equal(effects.dropped, 0, "an error reports no dropped answer");
    assert.equal(questions.requests.size, 0, "the refused question is released");
}
for (const action of ["decline", "cancel"]) { // Why Chuck must not decline or cancel.
    const { effects } = await ask(() => Promise.resolve({ action }));
    assert.equal(effects.replies.length, 1, `${action} becomes model feedback`);
    assert.equal(effects.replies[0].startTurnWhenIdle, false, `${action} feedback is steered into running work`);
}
console.log("Codex async-question refusal contract checks passed (stubbed client).");
