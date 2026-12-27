import { Children, useMemo, useRef, useState, type ComponentProps, type MouseEvent as ReactMouseEvent } from "react";
import ReactMarkdown, { defaultUrlTransform } from "react-markdown";
import type { Components } from "react-markdown";
import rehypeSanitize, { defaultSchema } from "rehype-sanitize";
import remarkGfm from "remark-gfm";
import type { Element } from "hast";
import { FencedCodeBlock } from "./FencedCodeBlock";
import { MermaidDiagram } from "./MermaidDiagram";
import { classifyFileLink, classifyMarkdownLink, resolveFromFile, type FileLink } from "./filePath";
import { PointerContextMenu, type PointerMenuState } from "../../ui/PointerContextMenu";
import { offerWebLink, webLinkActions } from "../../../lib/linkActions";
import { useRevealInFinder } from "../../../lib/revealInFinder";
import { useUiStore } from "../../../store/uiStore";
import { LocalImage } from "../AttachmentView";
import { useSourceTextRanges } from "../searchPassage";
import { markMarkdownSource } from "./searchMarkdown";
import type { Root } from "hast";

// The one sanitized Markdown renderer in the product. An assistant message and the
// file viewer's rendered Markdown form both go through it, so `rehypeSanitize`,
// the fenced-code override, the diagram rules, and file-link handling stay
// single-sourced and no second raw-markup insertion path exists
// (FS-03.R20/R37/R38/R51, TS-08.R57, INV §2).

// A `file://` link is one of the three forms an agent writes (FS-03.R51), and two
// separate gates drop it before the `a` override below can classify it: the
// sanitizer's allowed link protocols, and react-markdown's own URL transform.
// Both are widened for `file:` alone — `javascript:` and `data:` stay blocked
// exactly as before, and every other URL still goes through the shipped
// transform. The widening has no rendered effect on its own: a local path never
// reaches an `href`, because the override turns it into a viewer control or, on a
// surface with no viewer, into inert text (TS-05.R21).
const IMAGE_SCHEMA = {
  ...defaultSchema,
  protocols: {
    ...defaultSchema.protocols,
    href: [...(defaultSchema.protocols?.href ?? []), "file"],
    src: [...(defaultSchema.protocols?.src ?? []), "file"],
  },
};

function transformUrl(url: string): string {
  return classifyFileLink(url) ? url : defaultUrlTransform(url);
}

// A bare file name citing a line (`README.md:3`) is a file link, but the
// sanitizer reads `README.md:` as an unknown protocol and drops the href before
// the URL transform runs. This step runs ahead of the sanitizer and prefixes
// `./`, which names the same file and puts a slash before the colon, so the
// sanitizer no longer sees a protocol (FS-03.A34/R51).
const SCHEME_LIKE = /^[a-z][a-z0-9+.-]*:/i;

function keepBareFileLinks() {
  return (tree: Root) => {
    const walk = (node: Root | Element) => {
      for (const child of node.children) {
        if (child.type !== "element") continue;
        const href = child.tagName === "a" ? child.properties?.href : undefined;
        if (typeof href === "string" && SCHEME_LIKE.test(href) && !/^file:/i.test(href) && classifyFileLink(href)) {
          child.properties.href = `./${href}`;
        }
        walk(child);
      }
    };
    walk(tree);
  };
}

// A fence still being streamed is not valid diagram source, so a `mermaid` block becomes a diagram
// only once its closing fence has arrived (FS-03.R37). The block's source span carries that
// closing line; an open fence ends on its last content line.
const CLOSING_FENCE = /\n[ \t]{0,3}(?:`{3,}|~{3,})[ \t]*$/;

function fenceIsClosed(source: string, node: Element | undefined): boolean {
  const start = node?.position?.start.offset;
  const end = node?.position?.end.offset;
  if (start === undefined || end === undefined) return false;
  return CLOSING_FENCE.test(source.slice(start, end));
}

const WEB_LINK = /^(?:https?:)?\/\//i;

function WebLink({ href, children, ...rest }: ComponentProps<"a"> & { href: string }) {
  const pushError = useUiStore((state) => state.pushError);
  const [menu, setMenu] = useState<PointerMenuState | null>(null);
  return (
    <>
      <a
        {...rest}
        href={href}
        target="_blank"
        rel="noopener noreferrer"
        onContextMenu={(mouse) => {
          const { clientX: x, clientY: y } = mouse;
          offerWebLink(mouse, (url) => setMenu({ x, y, actions: webLinkActions(url, pushError) }));
        }}
      >
        {children}
      </a>
      <PointerContextMenu menu={menu} onClose={() => setMenu(null)} />
    </>
  );
}

export function SanitizedMarkdown({ text, onOpenFile, agentId, sourcePath, onOpenInBrowser, localLinks = true, highlightCode = true }: { text: string; highlightCode?: boolean; onOpenFile?: (link: FileLink) => void; agentId?: string; sourcePath?: string; onOpenInBrowser?: (path: string) => Promise<unknown>;
  /** False where the text has no workspace location, such as an uploaded copy:
   *  a local link then names no reachable file and offers no file actions. */
  localLinks?: boolean }) {
  const ranges = useSourceTextRanges(text);
  const rangesRef = useRef(ranges);
  rangesRef.current = ranges;
  // The component map must stay referentially stable for the life of the message: a new map
  // remounts every block under it, so rebuilding it per streamed delta drops a settled diagram
  // back to source and repeats main-thread Mermaid work (FS-03.R37, TS-08.R40). The fence check
  // and the current open-file handler are read through refs written on each render instead.
  const textRef = useRef(text);
  textRef.current = text;
  const openRef = useRef(onOpenFile);
  openRef.current = onOpenFile;
  const browserRef = useRef(onOpenInBrowser);
  browserRef.current = onOpenInBrowser;
  const reveal = useRevealInFinder();
  const revealRef = useRef(reveal);
  revealRef.current = reveal;
  const agentRef = useRef(agentId);
  agentRef.current = agentId;
  const localLinksRef = useRef(localLinks);
  localLinksRef.current = localLinks;
  const sourcePathRef = useRef(sourcePath);
  sourcePathRef.current = sourcePath;
  const searchPlugin = useMemo(() => () => (tree: Root) => markMarkdownSource(tree,textRef.current,rangesRef.current), []);
  const [menu, setMenu] = useState<PointerMenuState | null>(null);
  const pushError = useUiStore((state) => state.pushError);
  const onPathContextMenu = (mouse: ReactMouseEvent<HTMLButtonElement | HTMLSpanElement>) => {
    const { clientX: x, clientY: y } = mouse;
    offerWebLink(mouse, (path) => setMenu({ x, y, actions: webLinkActions(path, pushError, browserRef.current, revealRef.current) }));
  };
  const components = useMemo<Components>(() => ({
    pre({ node, children, className }) {
      const code = node?.children.find((child) => child.type === "element" && child.tagName === "code");
      if (!code || code.type !== "element") return <pre className={className}>{children}</pre>;
      const classes = String(code.properties.className ?? "");
      const language = /language-([^\s,]+)/.exec(classes)?.[1];
      // ReactMarkdown appends one display newline to a code node. Remove that
      // newline only; indentation and authored blank lines stay intact.
      const value = code.children.map((child) => child.type === "text" ? child.value : "").join("").replace(/\n$/, "");
      return (
        <div className={className} data-search-passage={node?.properties["data-search-passage"] ? "true" : undefined}>
          {language === "mermaid" && fenceIsClosed(textRef.current, code)
            ? <MermaidDiagram source={value} />
            : <FencedCodeBlock text={value} language={language} highlight={highlightCode && Boolean(language)} />}
          {Children.toArray(children).slice(1)}
        </div>
      );
    },
    // A wide table scrolls inside its own box instead of widening the reading
    // surface; the GFM table markup itself is unchanged (FS-03.R79, TS-08.R108).
    table({ node, ...rest }) {
      void node;
      return <div className="markdown-table"><table {...rest} /></div>;
    },
    img({ src, alt }) {
      const local = classifyMarkdownLink(src);
      if (local && agentRef.current) return <LocalImage agentId={agentRef.current} path={local.path} alt={alt ?? local.path} />;
      return <span className="markdown-image-placeholder">Image: {alt || "external image not loaded"}</span>;
    },
    // A link whose target is a local path opens the file viewer instead of
    // navigating the browser, which today leaves the conversation entirely
    // (FS-03.R51). A web link opens in a new tab (FS-03.R78); `mailto`, fragments
    // and rejected URLs keep plain anchor behavior.
    a({ href, children, node, ...rest }) {
      void node;
      const classified = classifyMarkdownLink(href);
      const link = classified && sourcePathRef.current
        ? { ...classified, path: resolveFromFile(sourcePathRef.current, classified.path) }
        : classified;
      if (!link && href && WEB_LINK.test(href)) return <WebLink href={href} {...rest}>{children}</WebLink>;
      if (!link) return <a href={href} {...rest}>{children}</a>;
      if (!localLinksRef.current) return <span data-local-link="unavailable">{children}</span>;
      if (!openRef.current) return <span className="file-link" data-file-path={link.path} onContextMenu={onPathContextMenu}>{children}</span>;
      return (
        <button
          type="button"
          className="file-link"
          data-file-path={link.path}
          onContextMenu={onPathContextMenu}
          onClick={() => openRef.current?.(link)}
        >
          {children}
        </button>
      );
    },
  }), [highlightCode]);
  // A settled message is not parsed again when a streamed delta elsewhere in the
  // transcript re-renders it: the element is reused until its own text or search
  // ranges change. Click handlers are read through refs; the values the build
  // itself reads (source path, agent, whether a viewer exists) are dependencies
  // (FS-03.R12, INV §16). Ranges are rebuilt on every render, so their content
  // is the dependency.
  const hasViewer = Boolean(onOpenFile);
  const rangesKey = JSON.stringify(ranges);
  const markdown = useMemo(() => (
    <ReactMarkdown
      remarkPlugins={[remarkGfm]}
      rehypePlugins={[keepBareFileLinks, [rehypeSanitize, IMAGE_SCHEMA], searchPlugin]}
      urlTransform={transformUrl}
      components={components}
    >
      {text}
    </ReactMarkdown>
  ), [text, rangesKey, sourcePath, agentId, hasViewer, localLinks, searchPlugin, components]);
  return (
    <>
      {markdown}
      <PointerContextMenu menu={menu} onClose={() => setMenu(null)} />
    </>
  );
}
