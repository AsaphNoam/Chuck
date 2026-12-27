import { useState } from "react";
import { CodeBlock } from "./CodeBlock";
import { Button } from "../../ui/Button";
import { CheckIcon, CopyIcon } from "../../ui/icons";
import { copyText } from "../../../lib/copyText";
import { useUiStore } from "../../../store/uiStore";

// FS-03.R145: wrapping is presentation only; copy the parser's original text.
export function FencedCodeBlock({ text, language = "text", highlight = true }: {
  text: string;
  language?: string;
  highlight?: boolean;
}) {
  const [wrap, setWrap] = useState(true);
  const [copyResult, setCopyResult] = useState<{ text: string; ok: boolean } | null>(null);
  const pushError = useUiStore((state) => state.pushError);
  const copied = copyResult?.text === text && copyResult.ok;
  const failed = copyResult?.text === text && !copyResult.ok;
  return (
    <div className={`markdown-code-block${wrap ? " is-wrapped" : ""}`}>
      <div className="markdown-code-actions">
        {failed && <span className="markdown-code-error" role="alert">Copy failed</span>}
        <Button type="button" variant="ghost" aria-pressed={wrap} onClick={() => setWrap((value) => !value)}>
          Wrap lines
        </Button>
        <Button type="button" variant="ghost" aria-label="Copy code" onClick={() => {
          setCopyResult(null);
          void copyText(text, pushError).then((ok) => setCopyResult({ text, ok }));
        }}>
          {copied ? <CheckIcon /> : <CopyIcon />}
          <span aria-live="polite">{copied ? "Copied" : "Copy"}</span>
        </Button>
      </div>
      {highlight ? (
        <CodeBlock language={language} preTag="pre" className="markdown-code-content" wrapLongLines={wrap}>{text}</CodeBlock>
      ) : <pre className="markdown-code-content"><code>{text}</code></pre>}
    </div>
  );
}
