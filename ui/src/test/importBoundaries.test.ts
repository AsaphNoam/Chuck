import fs from "node:fs";
import path from "node:path";
import ts from "typescript";
import { describe, expect, it } from "vitest";

// TS-08.R190: the dependency direction of the shared conversation code, checked
// over everything it loads at run time. Type-only imports are erased.
const src = path.resolve(process.cwd(), "src");
const name = (file: string) => path.relative(src, file).split(path.sep).join("/");
const effects = new Set(["window", "document", "navigator", "localStorage", "sessionStorage", "indexedDB", "fetch", "EventSource", "WebSocket", "XMLHttpRequest", "requestAnimationFrame", "setTimeout", "setInterval"]);

function resolveModule(from: string, specifier: string) {
  const base = path.resolve(path.dirname(from), specifier);
  const found = [base, ...[".ts", ".tsx", "/index.ts", "/index.tsx"].map((suffix) => base + suffix)].find((file) => fs.existsSync(file) && fs.statSync(file).isFile());
  if (!found) throw new Error(`Cannot resolve ${specifier} from ${name(from)}`);
  return found;
}

function inspect(file: string) {
  const source = ts.createSourceFile(file, fs.readFileSync(file, "utf8"), ts.ScriptTarget.Latest, true);
  const imports: string[] = [];
  const globals = new Set<string>();
  const visit = (node: ts.Node) => {
    if (ts.isImportDeclaration(node)) {
      const clause = node.importClause;
      const named = clause?.namedBindings;
      const erased = clause && (clause.isTypeOnly || (!clause.name && named && ts.isNamedImports(named) && named.elements.length > 0 && named.elements.every((item) => item.isTypeOnly)));
      if (!erased) imports.push((node.moduleSpecifier as ts.StringLiteral).text);
      return;
    }
    if (ts.isExportDeclaration(node) && node.moduleSpecifier && !node.isTypeOnly) imports.push((node.moduleSpecifier as ts.StringLiteral).text);
    if (ts.isCallExpression(node) && node.expression.kind === ts.SyntaxKind.ImportKeyword) {
      const target = node.arguments[0];
      if (!ts.isStringLiteralLike(target)) throw new Error(`Computed import in ${name(file)}`);
      imports.push(target.text);
    }
    if (ts.isTypeNode(node)) return;
    if (ts.isIdentifier(node) && effects.has(node.text)
      && !(ts.isPropertyAccessExpression(node.parent) && node.parent.name === node)
      && !(ts.isPropertyAssignment(node.parent) && node.parent.name === node)) globals.add(node.text);
    ts.forEachChild(node, visit);
  };
  visit(source);
  return { imports, globals: [...globals] };
}

/** Every local module and package an entry loads, and the browser globals used. */
function loads(entry: string) {
  const modules = new Set<string>();
  const packages = new Set<string>();
  const globals = new Set<string>();
  const queue = [path.join(src, entry)];
  while (queue.length) {
    const file = queue.pop()!;
    if (modules.has(name(file))) continue;
    modules.add(name(file));
    const found = inspect(file);
    for (const item of found.globals) globals.add(`${name(file)}: ${item}`);
    for (const specifier of found.imports) {
      if (specifier.startsWith(".")) queue.push(resolveModule(file, specifier));
      else packages.add(specifier);
    }
  }
  return { modules: [...modules].sort(), packages: [...packages].sort(), globals: [...globals].sort() };
}

const shellModule = (module: string) => /^(store|remote|features)\//.test(module) || ["api/sse.ts", "api/client.ts", "api/config.ts"].includes(module);

describe("conversation import boundaries", () => {
  it("keeps the projection free of React, stores, network and DOM effects", () => {
    expect(loads("lib/conversation.ts")).toEqual({ modules: ["lib/conversation.ts"], packages: [], globals: [] });
  });

  it("keeps question rules pure and the shared card away from both shells", () => {
    expect(loads("lib/questionForm.ts")).toMatchObject({ packages: [], globals: [] });
    const card = loads("components/chat/renderers/QuestionCard.tsx");
    expect(card.modules.filter(shellModule)).toEqual([]);
    expect(card.packages).toEqual(["react"]);
  });

  // TS-08.R191: window transitions know nothing of Query, React or the page.
  it("keeps the phone's window transitions free of scheduling and the page", () => {
    expect(loads("remote/history.ts")).toEqual({ modules: ["remote/history.ts"], packages: [], globals: [] });
  });

  // The same check must see what it forbids, including through another module.
  it("notices a store, a package, a browser global and an indirect import", () => {
    const store = loads("store/transcriptStore.ts");
    expect(store.modules).toContain("lib/conversation.ts");
    expect(store.packages).toContain("zustand");
    expect(loads("lib/annotations.ts").globals).toContain("lib/annotations.ts: window");
    const desktop = loads("components/chat/DesktopQuestion.tsx");
    expect(desktop.modules.filter(shellModule)).toEqual(expect.arrayContaining(["store/transcriptStore.ts", "store/agentStore.ts", "api/sse.ts"]));
  });
});
