// Dropping a component on a connection puts it in between: the holder's
// reference now points at the new component, and the new component refers to
// what the holder referred to. Only where the types fit on both sides
// (a loki.process on a logs connection, never a prometheus.relabel).
import { parseAttrPath, type Catalog, type Model, type ModelEdge, type Op } from './api';
import { argType, base, exportType } from './types';

export interface InsertPlan {
  /** The new component's argument that refers to the old target. */
  arg: string;
  /** The new component's export the holder will refer to. */
  export: string;
}

// When a component has more than one fitting argument or export, the usual one.
const PREFERRED = ['forward_to', 'receiver', 'targets', 'output', 'input'];
const rank = (name: string) => {
  const i = PREFERRED.indexOf(name);
  return i < 0 ? PREFERRED.length : i;
};

/** How a component fits into a connection, or null if it does not. */
export function insertPlan(component: string, edge: ModelEdge, model: Model, catalog: Catalog): InsertPlan | null {
  const c = catalog.get(component);
  if (!c || edge.expr) return null;
  const holder = model.nodes.find((n) => n.id === edge.holder);
  const exporter = model.nodes.find((n) => n.id === edge.exporter);
  if (!holder || !exporter?.ref) return null;
  // The type flowing over the connection, as either end declares it.
  const held = argType(holder, edge.attr, catalog);
  const exported = exportType(exporter, edge.export, catalog, model);
  const want = held ?? exported;
  const give = exported ?? held;
  if (!want || !give) return null;
  const exp = (c.exports ?? []).filter((e) => base(e.type) === base(want)).sort((a, b) => rank(a.name) - rank(b.name))[0];
  const arg = (c.args ?? []).filter((a) => a.kind === 'attr' && base(a.type) === base(give)).sort((a, b) => rank(a.name) - rank(b.name))[0];
  return exp && arg ? { arg: arg.name, export: exp.name } : null;
}

/** A label for a new component that is free in the scope: default, default_2, … */
export function freeLabel(component: string, scope: string, model: Model): string {
  const taken = new Set(model.nodes.filter((n) => n.scope === scope && n.component === component).map((n) => n.label));
  let label = 'default';
  for (let i = 2; taken.has(label); i++) label = `default_${i}`;
  return label;
}

/** The edits that insert the component: one batch, so one undo step. */
export function insertOps(component: string, edge: ModelEdge, plan: InsertPlan, model: Model): { ops: Op[]; id: string } | null {
  const holder = model.nodes.find((n) => n.id === edge.holder);
  const exporter = model.nodes.find((n) => n.id === edge.exporter);
  if (!holder || !exporter?.ref) return null;
  const label = freeLabel(component, holder.scope, model);
  const id = `${holder.scope}/${component}.${label}`;
  const { path, name } = parseAttrPath(edge.attr);
  return {
    id,
    ops: [
      { op: 'addBlock', scope: holder.scope, component, label },
      { op: 'connect', node: id, path: [], name: plan.arg, ref: `${exporter.ref}.${edge.export}` },
      { op: 'replaceRef', node: edge.holder, path, name, index: edge.index, ref: `${component}.${label}.${plan.export}` },
    ],
  };
}
