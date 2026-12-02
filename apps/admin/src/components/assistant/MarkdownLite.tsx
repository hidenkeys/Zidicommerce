import type { ReactNode } from 'react';
function inline(text: string): ReactNode[] {
  return text.split(/(\*\*[^*]+\*\*|`[^`]+`)/g).map((part, index) => part.startsWith('**') && part.endsWith('**') ? <strong key={index}>{part.slice(2, -2)}</strong> : part.startsWith('`') && part.endsWith('`') ? <code key={index}>{part.slice(1, -1)}</code> : part);
}
/** Deliberately small, text-only Markdown parser. HTML remains escaped by React. */
export function MarkdownLite({ text }: { text: string }) {
  const blocks: ReactNode[] = [];
  let paragraph: string[] = [], bullets: string[] = [];
  function flush() {
    if (paragraph.length) { blocks.push(<p key={blocks.length}>{inline(paragraph.join('\n'))}</p>); paragraph = []; }
    if (bullets.length) { blocks.push(<ul key={blocks.length}>{bullets.map((line, i) => <li key={i}>{inline(line)}</li>)}</ul>); bullets = []; }
  }
  for (const line of text.split('\n')) {
    const bullet = /^\s*[-*]\s+(.+)$/.exec(line);
    if (bullet) { if (paragraph.length) flush(); bullets.push(bullet[1]); }
    else if (!line.trim()) flush();
    else { if (bullets.length) flush(); paragraph.push(line); }
  }
  flush();
  return <div className="zidi-markdown">{blocks}</div>;
}
