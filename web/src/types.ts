// Connection rules for the canvas, from the catalog's Go types.
import { isReceiverType, type Catalog, type Model, type ModelNode } from './api';

/** Base type of an argument: []loki.LogsReceiver -> loki.LogsReceiver. */
export const base = (t: string) => t.replace(/^\[\]/, '').replace(/^map\[string\]/, '');

/** Export types worth a handle (ports that can be wired), excluding plain values and secrets. */
export function linkableTypes(catalog: Catalog): Set<string> {
  const out = new Set<string>();
  for (const c of catalog.values()) {
    for (const e of c.exports ?? []) {
      if (/^(string|int|bool|float|map\[string\]string)$/.test(e.type) || e.type.includes('alloytypes.')) continue;
      out.add(base(e.type));
    }
  }
  return out;
}

export function argType(n: ModelNode | undefined, attr: string, catalog: Catalog): string | undefined {
  if (!n) return undefined;
  if (n.kind === 'component') return catalog.get(n.component)?.args?.find((a) => a.name === attr && a.kind === 'attr')?.type;
  return undefined;
}

/** Type of an export; follows custom components to the builtin their export refers to. */
export function exportType(n: ModelNode | undefined, exp: string, catalog: Catalog, model: Model, depth = 0): string | undefined {
  if (!n || depth > 6) return undefined;
  const c = catalog.get(n.component);
  if (c) return c.exports?.find((e) => e.name === exp)?.type;
  if (n.origin === 'custom') {
    // The declare's export block holds `value = <ref>`; find the edge from it.
    const declare = model.nodes.find((d) => d.kind === 'declare' && d.label === n.component);
    const exportNode = declare && model.nodes.find((x) => x.kind === 'export' && x.parent === declare.id && x.label === exp);
    const edge = exportNode && model.edges.find((e) => e.holder === exportNode.id && e.attr === 'value');
    if (edge) return exportType(model.nodes.find((x) => x.id === edge.exporter), edge.export, catalog, model, depth + 1);
  }
  return undefined;
}

/** Whether an export of type exp may be referenced by an argument of type arg (unknown = allowed). */
export function compatible(arg: string | undefined, exp: string | undefined): boolean {
  if (!arg || !exp) return true;
  const a = base(arg);
  const e = base(exp);
  if (a === e) return true;
  // Receivers only into the same kind of receiver.
  if (isReceiverType(a) || isReceiverType(e)) return false;
  // `any`-typed arguments (e.g. export values) accept everything.
  return a === 'interface {}' || a === 'any';
}

export interface ConnInfo {
  holder: string;
  attr: string;
  exporter: string;
  export: string;
}

/** Interpret a drag between two handles: which side holds the reference. */
export function connInfo(source: string, sourceHandle: string | null, target: string, targetHandle: string | null): ConnInfo | null {
  const parse = (h: string | null) => {
    const m = h && /^(attr|export):(.+)@[LR]$/.exec(h);
    return m ? { kind: m[1], name: m[2] } : null;
  };
  const s = parse(sourceHandle);
  const t = parse(targetHandle);
  if (!s || !t) return null;
  if (s.kind === 'attr' && t.kind === 'export') return { holder: source, attr: s.name, exporter: target, export: t.name };
  if (s.kind === 'export' && t.kind === 'attr') return { holder: target, attr: t.name, exporter: source, export: s.name };
  return null;
}

/** Why a connection is not allowed, or null if it is. */
export function connectionProblem(ci: ConnInfo | null, model: Model, catalog: Catalog): string | null {
  if (!ci) return 'Connect an output (right) to an input (left).';
  const holder = model.nodes.find((n) => n.id === ci.holder);
  const exporter = model.nodes.find((n) => n.id === ci.exporter);
  if (!holder || !exporter) return 'Unknown node.';
  if (holder.id === exporter.id) return 'A component cannot reference itself.';
  if (holder.scope !== exporter.scope) return 'Both must be in the same declare (or both at the top level).';
  if (!exporter.ref) return 'This block cannot be referenced.';
  const at = argType(holder, ci.attr, catalog);
  const et = exportType(exporter, ci.export, catalog, model);
  if (!compatible(at, et)) return `${ci.attr} takes ${at}, but ${ci.export} is ${et}.`;
  return null;
}

const CONFIG_BLOCKS = new Set(['argument', 'export', 'declare', 'foreach']);

/**
 * The page in Grafana's Alloy documentation for a node, for the Alloy version of the catalog
 * (e.g. v1.22.1 → /docs/alloy/v1.22/). Custom and imported modules have none.
 */
export function docsUrl(n: ModelNode, alloy: string): string | null {
  const m = /^v?(\d+)\.(\d+)/.exec(alloy);
  const base = `https://grafana.com/docs/alloy/${m ? `v${m[1]}.${m[2]}` : 'latest'}/reference`;
  const name = n.component;
  if (!/^[a-z0-9_.]+$/.test(name)) return null;
  if (n.kind === 'config' || n.kind === 'import' || (CONFIG_BLOCKS.has(name) && (n.kind !== 'component' || name === 'foreach'))) {
    return `${base}/config-blocks/${name}/`;
  }
  if (n.kind === 'component' && n.origin === 'builtin') return `${base}/components/${name.split('.')[0]}/${name}/`;
  return null;
}
