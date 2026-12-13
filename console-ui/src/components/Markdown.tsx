import type { ReactNode } from "react";
import { Content } from "@patternfly/react-core";

// A small, safe Markdown subset for operator descriptions: paragraphs,
// "- " lists, "## " headings, **bold**, *italic*, `code` and [links](https://…).
// Nothing is ever rendered as HTML.
function inline(text: string): ReactNode[] {
  const out: ReactNode[] = [];
  const re = /(\*\*[^*]+\*\*|\*[^*]+\*|`[^`]+`|\[[^\]]+\]\(https?:\/\/[^)\s]+\))/g;
  let last = 0, m: RegExpExecArray | null, i = 0;
  while ((m = re.exec(text))) {
    if (m.index > last) out.push(text.slice(last, m.index));
    const t = m[0];
    if (t.startsWith("**")) out.push(<b key={i++}>{t.slice(2, -2)}</b>);
    else if (t.startsWith("`")) out.push(<code key={i++} className="sk8s-mono">{t.slice(1, -1)}</code>);
    else if (t.startsWith("[")) {
      const [, label, href] = /^\[([^\]]+)\]\(([^)]+)\)$/.exec(t)!;
      out.push(<a key={i++} href={href} target="_blank" rel="noopener noreferrer">{label}</a>);
    } else out.push(<i key={i++}>{t.slice(1, -1)}</i>);
    last = m.index + t.length;
  }
  if (last < text.length) out.push(text.slice(last));
  return out;
}

export function Markdown({ text }: { text?: string }) {
  if (!text) return null;
  const blocks = text.replace(/\r/g, "").trim().split(/\n\s*\n/);
  return (
    <Content>
      {blocks.map((b, i) => {
        const lines = b.split("\n");
        if (lines.every((l) => /^\s*[-*] /.test(l))) return <ul key={i}>{lines.map((l, j) => <li key={j}>{inline(l.replace(/^\s*[-*] /, ""))}</li>)}</ul>;
        if (/^#{1,4} /.test(b)) return <h3 key={i}>{inline(b.replace(/^#+ /, ""))}</h3>;
        return <p key={i}>{inline(lines.join(" "))}</p>;
      })}
    </Content>
  );
}
