// The regex tester: which fields it can test, how Alloy applies them, and the
// server call that runs them with Go's regexp (the engine Alloy uses).
import { inProject, type Attr, type Block, type BlockRef } from './api';

export type RegexMode = 'first' | 'all' | 'relabel';

/** How Alloy uses one kind of expression field. */
export interface RegexKind {
  mode: RegexMode;
  /** One line on what a match means for this block. */
  means: string;
  /** What a matching line is called in the results. */
  hit: string;
}

const KINDS: Record<string, RegexKind> = {
  'stage.regex expression': { mode: 'first', means: 'The first match in the line counts; named groups become extracted fields.', hit: 'match' },
  'stage.drop expression': { mode: 'first', means: 'Lines that match are dropped.', hit: 'dropped' },
  'stage.multiline firstline': { mode: 'first', means: 'A matching line starts a new entry; the lines after it are joined to it.', hit: 'new entry' },
  'stage.replace expression': { mode: 'all', means: 'Every match counts; the text of each capture group is replaced.', hit: 'replaced' },
  'rule regex': { mode: 'relabel', means: 'The whole value must match (Alloy wraps it in ^(?:…)$); replacement can use $1 and ${name}.', hit: 'match' },
  'write_relabel_config regex': { mode: 'relabel', means: 'The whole value must match (Alloy wraps it in ^(?:…)$); replacement can use $1 and ${name}.', hit: 'match' },
};

export function regexKind(block: string, attr: string): RegexKind | undefined {
  return KINDS[`${block} ${attr}`];
}

/** The text of an Alloy string literal ("…" or `…`), or null for anything else. */
export function decodeString(text: string): string | null {
  if (/^`[^`]*`$/.test(text)) return text.slice(1, -1);
  if (!/^"[\s\S]*"$/.test(text)) return null;
  try {
    return JSON.parse(text) as string;
  } catch {
    return null;
  }
}

/**
 * An Alloy string literal for value. Raw `…` strings are kept (and chosen for
 * new text with backslashes, as regexes are easier to read without escaping).
 */
export function encodeString(value: string, previous?: string): string {
  const raw = previous ? previous.startsWith('`') : value.includes('\\');
  if (raw && !value.includes('`')) return '`' + value + '`';
  return JSON.stringify(value);
}

/** What the tester was opened on. */
export interface RegexTarget {
  node: string;
  /** e.g. loki.process "parse_nginx" */
  title: string;
  block: string;
  attr: string;
  path: BlockRef[];
  kind: RegexKind;
  /** The field's literal as it is in the file. */
  text: string;
  /** relabel: the replacement literal, when set. */
  replacement?: string;
  /** stage.regex/stage.drop: the extracted field the stage reads instead of the line. */
  source?: string;
}

/** A target for an attribute of a block, or undefined when it is not testable here. */
export function regexTarget(node: { id: string; component: string; label: string }, block: string, path: BlockRef[], attr: Attr, siblings: Attr[]): RegexTarget | undefined {
  const kind = regexKind(block, attr.name);
  if (!kind || attr.kind !== 'value' || decodeString(attr.text) === null) return undefined;
  const sib = (n: string) => siblings.find((a) => a.name === n)?.text;
  const source = sib('source');
  return {
    node: node.id,
    title: `${node.component}${node.label ? ` "${node.label}"` : ''}`,
    block,
    attr: attr.name,
    path,
    kind,
    text: attr.text,
    replacement: kind.mode === 'relabel' ? sib('replacement') : undefined,
    source: source !== undefined ? (decodeString(source) ?? source) : undefined,
  };
}

export interface Span { from: number; to: number }
export interface Group { name?: string; index: number; value: string; span?: Span }
export interface Match { span: Span; groups: Group[] }
export interface LineResult { matches: Match[]; replaced?: string }
/** Why an expression does not compile, in plain words, and where. */
export interface RegexProblem { what: string; hint?: string; span?: Span }
export interface RegexResult { error?: string; problem?: RegexProblem; warnings?: string[]; groups: string[]; lines: LineResult[]; clipped?: boolean }

export const MAX_LINES = 2000;
export const MAX_SAMPLE_BYTES = 1 << 20;

export async function testRegex(pattern: string, mode: RegexMode, lines: string[], replacement?: string, signal?: AbortSignal): Promise<RegexResult> {
  const res = await fetch(inProject('/api/regex'), {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ pattern, mode, lines: lines.slice(0, MAX_LINES), ...(replacement !== undefined ? { replacement } : {}) }),
    signal,
  });
  if (!res.ok) throw new Error(`${res.status} ${await res.text()}`);
  return (await res.json()) as RegexResult;
}

/** Where the tester points: a field of a block of a node. */
export interface RegexAt { node: string; path: BlockRef[]; block: string; attr: string }

/** The tester's target as the field is now in the model, or null when it is gone. */
export function liveTarget(model: { nodes: { id: string; component: string; label: string; attrs: Attr[]; blocks: Block[] }[] }, at: RegexAt): RegexTarget | null {
  const node = model.nodes.find((n) => n.id === at.node);
  if (!node) return null;
  let attrs = node.attrs;
  let blocks = node.blocks;
  for (const ref of at.path) {
    const b = blocks.find((x) => x.name === ref.name && x.index === ref.index);
    if (!b) return null;
    attrs = b.attrs;
    blocks = b.blocks;
  }
  const attr = attrs.find((a) => a.name === at.attr);
  return (attr && regexTarget(node, at.block, at.path, attr, attrs)) ?? null;
}
