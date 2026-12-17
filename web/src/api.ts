// Types mirror server/core/model.go and catalog/catalog.go.

export interface Range { from: number; to: number; line: number }

export interface Attr {
  name: string;
  kind: 'refs' | 'value' | 'expr';
  text: string;
  refs?: string[];
  range: Range;
  /** Set when the value is a plain map or list literal without comments. */
  shape?: 'map' | 'list';
  /** Its items in order: key (maps only) and the value expression, verbatim. */
  entries?: { key?: string; text: string }[];
}

export interface Block {
  name: string;
  label?: string;
  index: number;
  range: Range;
  comment?: string;
  attrs: Attr[];
  blocks: Block[];
}

export type NodeKind = 'component' | 'declare' | 'argument' | 'export' | 'import' | 'config';

export interface ModelNode {
  id: string;
  kind: NodeKind;
  component: string;
  label: string;
  ref?: string;
  origin?: 'builtin' | 'custom' | 'imported' | 'unknown';
  scope: string;
  parent?: string;
  file: string;
  range: Range;
  comment?: string;
  attrs: Attr[];
  blocks: Block[];
  exports: string[];
  arguments?: string[];
  /** Custom and imported components: the file with their declare. */
  defined?: string;
  /** Import blocks: the project file or folder they load, if found. */
  target?: string;
  note?: string;
}

export interface ModelEdge {
  id: string;
  source: string;
  sourceHandle: string;
  target: string;
  targetHandle: string;
  holder: string;
  attr: string;
  index: number;
  exporter: string;
  export: string;
  push: boolean;
  expr?: boolean;
}

export interface Problem {
  severity: 'error' | 'warning';
  message: string;
  file: string;
  range: Range;
  node?: string;
  /** A kind of problem the app can help with; fix is that help. */
  code?: 'deprecated-stdlib' | 'quoted-call' | 'arg-count' | 'list-in-list' | 'relabel-rule' | 'no-output';
  /** A rename (old → new), or a new value for one attribute (label, path, name, value). */
  fix?: { old?: string; new?: string; label?: string; path?: BlockRef[]; name?: string; value?: string; edit?: { from: number; to: number; text: string } };
}

export interface Pos { x: number; y: number }
export interface Layout { version?: number; nodes: Record<string, Pos> }
export interface Import { label: string; kind: string; scope: string; node: string; target?: string; note?: string; declares: Declare[] }
export interface Declare { name: string; namespace: string; file: string; arguments: string[]; exports: string[] }

export interface Model {
  path: string;
  alloy: string;
  files: { path: string; text: string; hash: string; broken?: boolean }[];
  scopes: { id: string; kind: string; name: string; file: string; parent?: string; node?: string }[];
  nodes: ModelNode[];
  edges: ModelEdge[];
  problems: Problem[];
  declares: Declare[];
  imports: Import[];
  layouts: Record<string, Layout>;
  readOnly: boolean;
}

export interface BlockRef { name: string; index: number }

/** Edit operation, mirrors server/core/edit.go. */
export interface Op {
  op:
    | 'addBlock' | 'removeBlock' | 'renameBlock' | 'setAttr' | 'unsetAttr'
    | 'connect' | 'disconnect' | 'replaceRef' | 'updateStdlib' | 'addNestedBlock' | 'removeNestedBlock' | 'moveNestedBlock';
  node?: string;
  file?: string;
  scope?: string;
  component?: string;
  label?: string;
  path?: BlockRef[];
  name?: string;
  value?: string;
  ref?: string;
  index?: number;
  to?: number;
  removeRefs?: boolean;
}

export interface Change { path: string; before: string; after: string }
export interface EditResult { model: Model; changes: Change[] }

export class ApiError extends Error {
  constructor(message: string, readonly status: number) {
    super(message);
  }
}

export interface Project { name: string; alloy: string; files: string[]; dirs: string[]; readOnly: boolean }
export interface ProjectInfo { id: string; name: string; git: boolean }

export interface CatalogField {
  name: string;
  kind: 'attr' | 'block' | 'enum' | 'label' | string;
  type: string;
  optional?: boolean;
  default?: string;
  repeated?: boolean;
  fields?: CatalogField[];
}

export interface CatalogComponent {
  name: string;
  stability: string;
  community?: boolean;
  args: CatalogField[] | null;
  exports: CatalogField[] | null;
}

export type Catalog = Map<string, CatalogComponent>;

/** The project the app works on: from the page's #p=, empty for the only one. */
export const currentProject = new URLSearchParams(window.location.hash.slice(1)).get('p') ?? '';

/** Adds the project to a project API URL. */
export function inProject(url: string): string {
  if (!currentProject || url.startsWith('/api/catalog') || url.startsWith('/api/stdlib') || url.startsWith('/api/relabel') || url.startsWith('/api/projects')) return url;
  return url + (url.includes('?') ? '&' : '?') + 'project=' + encodeURIComponent(currentProject);
}

async function get<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(inProject(url), init);
  if (!res.ok) {
    let msg = `${res.status} ${res.statusText}`;
    try {
      msg = (await res.json()).error ?? msg;
    } catch {
      /* not JSON */
    }
    throw new ApiError(msg, res.status);
  }
  if (res.status === 204) return undefined as T;
  return res.json() as Promise<T>;
}

const send = <T>(method: string, url: string, body: unknown) =>
  get<T>(url, { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });

export const applyOps = (open: string, ops: Op[], base: Record<string, string>) =>
  send<EditResult>('POST', '/api/apply', { open, ops, base });
export const writeFiles = (open: string, files: { path: string; text: string; base: string }[]) =>
  send<EditResult>('PUT', '/api/files', { open, files });
export const saveLayout = (file: string, layout: Layout) => send<void>('PUT', '/api/layout', { file, layout });

export interface Step { name: 'syntax' | 'validate' | 'check'; status: 'ok' | 'failed' | 'skipped'; detail?: string; seconds?: string }
export interface Validation { ok: boolean; steps: Step[]; problems: Problem[] }
export interface Commit { hash: string; short: string; subject: string; date: string }
export interface FileChange { path: string; status: 'modified' | 'added' | 'deleted'; deployable: boolean; before: string; after: string }
export interface GitStatus {
  repo: boolean;
  branch?: string;
  target?: string;
  remote?: string;
  remoteUrl?: string;
  ahead: number;
  head?: Commit;
  changes: FileChange[];
  collectorUrl?: string;
  problem?: string;
}
export interface DeployResult { commit?: Commit; pushed: boolean; branch: string; remote: string; collectorUrl?: string; validation: Validation }
/** A deploy that stopped: maybe after a local commit, maybe on validation. */
export interface DeployFailure { error: string; committed?: Commit | null; validation?: Validation | null }

export const validate = () => send<Validation>('POST', '/api/validate', {});
export const fetchGit = () => get<GitStatus>('/api/git', { cache: 'no-store' });

export async function deploy(message: string): Promise<{ ok: true; result: DeployResult } | { ok: false; failure: DeployFailure }> {
  const res = await fetch(inProject('/api/deploy'), { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ message }) });
  const body = await res.json().catch(() => ({ error: res.statusText }));
  return res.ok ? { ok: true, result: body as DeployResult } : { ok: false, failure: body as DeployFailure };
}

/** Same as core.Hash on the server: first 12 bytes of SHA-256, hex. */
export async function hashText(text: string): Promise<string> {
  const d = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(text));
  return [...new Uint8Array(d).slice(0, 12)].map((b) => b.toString(16).padStart(2, '0')).join('');
}

/** "stage.match[1].stage.regex[0].expression" -> path + name. */
export function parseAttrPath(attr: string): { path: BlockRef[]; name: string } {
  const path: BlockRef[] = [];
  const re = /^([A-Za-z_][\w.]*?)\[(\d+)\]\./;
  let rest = attr;
  for (let m = re.exec(rest); m; m = re.exec(rest)) {
    path.push({ name: m[1], index: Number(m[2]) });
    rest = rest.slice(m[0].length);
  }
  return { path, name: rest };
}

export const fetchProject = () => get<Project>('/api/project', { cache: 'no-store' });
export const fetchProjects = () => get<{ projects: ProjectInfo[]; readOnly: boolean }>('/api/projects', { cache: 'no-store' });
/** An import path a rename rewrote, or could not rewrite (reason). */
export interface ImportFix {
  file: string;
  label: string;
  target: string;
  from?: string;
  to?: string;
  reason?: string;
}
export interface Renamed {
  path: string;
  imports: ImportFix[];
  notUpdated: ImportFix[];
}
export const renameEntry = (from: string, to: string) => send<Renamed>('POST', '/api/rename', { from, to });
/** A block in another file that uses what a delete removes. */
export interface Reference {
  file: string;
  node: string;
  name: string;
  why: string;
}
export const deleteReferences = (path: string) =>
  get<{ references: Reference[] }>(`/api/delete?path=${encodeURIComponent(path)}`, { cache: 'no-cache' }).then((r) => r.references);
export const deleteEntry = (path: string, removeRefs: boolean) =>
  send<{ removed: Reference[] }>('POST', '/api/delete', { path, removeRefs });
export const createEntry = (path: string, kind: 'file' | 'folder') => send<{ path: string }>('POST', '/api/create', { path, kind });
export const fetchModel = (path: string) => get<Model>(`/api/open?path=${encodeURIComponent(path)}`);
/** The pipeline as Alloy runs it: module instances opened up in place (read-only). */
export const fetchExpanded = (path: string) => get<Model>(`/api/expand?path=${encodeURIComponent(path)}`, { cache: 'no-cache' });
export const fetchCatalog = async (): Promise<Catalog> =>
  new Map((await get<CatalogComponent[]>('/api/catalog', { cache: 'no-cache' })).map((c) => [c.name, c]));

/** An action of a relabel rule (server/core/relabel.go). */
export interface RelabelAction { name: string; doc: string; uses: string[]; needs?: string[] }
export const fetchRelabel = () => get<RelabelAction[]>('/api/relabel');

/** A function of Alloy's standard library (server/core/stdlib.go). */
export interface StdlibFunc { name: string; params: string[]; list?: boolean; doc: string; example: string; deprecated?: string; experimental?: boolean }
export const fetchStdlib = () => get<StdlibFunc[]>('/api/stdlib');

/** Receivers are pushed to: matches catalog.IsReceiverType on the server. */
export const isReceiverType = (t: string) => /LogsReceiver|otelcol\.Consumer|Appendable/.test(t);
