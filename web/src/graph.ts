// Turns the server model into React Flow nodes and edges, laid out with dagre.
import dagre from '@dagrejs/dagre';
import type { Edge, Node } from '@xyflow/react';
import {
  inferEdgeSignals,
  inferPipelineStage,
  inferSignalsFromComponentName,
  type PipelineStage,
  SignalKind,
} from '@grafana/alloy-pipeline-graph';
import { isReceiverType, type Catalog, type Model, type ModelNode, type Pos } from './api';
import { linkableTypes } from './types';

export interface PortHandle {
  id: string; // React Flow handle id, unique per node
  label: string;
  side: 'left' | 'right';
  connected: boolean;
}

export interface CanvasNodeData extends Record<string, unknown> {
  node: ModelNode;
  handles: PortHandle[];
  stage: PipelineStage;
  signals: SignalKind[];
  problems: number;
  /** The worst problem on the node: red dot for errors, orange for warnings only. */
  problemLevel?: 'error' | 'warning';
  childCount: number;
}

export interface CanvasEdgeData extends Record<string, unknown> {
  signal: SignalKind;
  expr: boolean;
  holder: string;
  attr: string;
  index: number;
}

export type CanvasNode = Node<CanvasNodeData>;
export type CanvasEdge = Edge<CanvasEdgeData>;

// Sizes used both for layout and rendering, so dagre and the DOM agree.
export const SIZE = {
  componentWidth: 260,
  headerHeight: 54,
  rowHeight: 22,
  portWidth: 180,
  portHeight: 40,
  smallWidth: 200,
  smallHeight: 44,
  declarePad: 28,
  declareHeader: 44,
};

const handleId = (name: string, side: 'left' | 'right') => `${name}@${side === 'left' ? 'L' : 'R'}`;
const handleLabel = (name: string) => name.replace(/^(attr|export):/, '');

let linkable: Set<string> | null = null;

/**
 * Handles a node always shows, so it can be wired before it has any edges.
 * Inputs are on the left, outputs on the right: a receiver export is an input
 * (data is pushed into it), forward_to is an output; a targets export is an
 * output and a targets argument an input.
 */
function catalogHandles(n: ModelNode, catalog: Catalog): { name: string; side: 'left' | 'right' }[] {
  const out: { name: string; side: 'left' | 'right' }[] = [];
  if (n.kind === 'argument') {
    out.push({ name: 'export:value', side: 'left' }, { name: 'export:value', side: 'right' });
    return out;
  }
  if (n.kind === 'export') {
    out.push({ name: 'attr:value', side: 'left' }, { name: 'attr:value', side: 'right' });
    return out;
  }
  if (n.kind !== 'component') return out;
  const c = catalog.get(n.component);
  if (c) {
    linkable ??= linkableTypes(catalog);
    for (const a of c.args ?? []) {
      if (a.kind !== 'attr') continue;
      const t = a.type.replace(/^\[\]/, '');
      if (isReceiverType(t)) out.push({ name: `attr:${a.name}`, side: 'right' });
      else if (linkable.has(t)) out.push({ name: `attr:${a.name}`, side: 'left' });
    }
    for (const e of c.exports ?? []) {
      out.push({ name: `export:${e.name}`, side: isReceiverType(e.type) ? 'left' : 'right' });
    }
  } else if (n.origin === 'custom' || n.origin === 'imported') {
    for (const a of n.arguments ?? []) {
      out.push({ name: `attr:${a}`, side: a === 'forward_to' ? 'right' : 'left' });
    }
    for (const e of n.exports) {
      out.push({ name: `export:${e}`, side: e === 'receiver' || e === 'input' ? 'left' : 'right' });
    }
  }
  return out;
}

function nodeSize(n: ModelNode, handles: PortHandle[]): { width: number; height: number } {
  if (n.kind === 'argument' || n.kind === 'export') return { width: SIZE.portWidth, height: SIZE.portHeight };
  const left = handles.filter((h) => h.side === 'left').length;
  const right = handles.filter((h) => h.side === 'right').length;
  const rows = Math.max(left, right);
  if (n.kind === 'import' || n.kind === 'config' || n.kind === 'declare') {
    return { width: SIZE.smallWidth, height: SIZE.smallHeight + rows * SIZE.rowHeight };
  }
  return { width: SIZE.componentWidth, height: SIZE.headerHeight + (rows ? rows * SIZE.rowHeight + 8 : 0) };
}

/** Signals per node: from the component name, then spread along edges to custom/unknown nodes. */
function inferSignals(model: Model): Map<string, SignalKind[]> {
  const sig = new Map<string, SignalKind[]>();
  for (const n of model.nodes) sig.set(n.id, inferSignalsFromComponentName(n.component));
  const known = (id: string) => (sig.get(id) ?? []).filter((s) => s !== SignalKind.Other);
  for (let pass = 0; pass < 6; pass++) {
    let changed = false;
    for (const e of model.edges) {
      for (const [a, b] of [
        [e.source, e.target],
        [e.target, e.source],
      ]) {
        if (known(a).length === 0 && known(b).length > 0) {
          sig.set(a, known(b));
          changed = true;
        }
      }
    }
    if (!changed) break;
  }
  return sig;
}

/**
 * positions: where nodes are now (this session) and saved sidecar positions,
 * relative to their parent; they win over the automatic layout.
 */
export function buildGraph(
  model: Model,
  catalog: Catalog,
  positions: Map<string, Pos> = new Map(),
  editable = false,
): { nodes: CanvasNode[]; edges: CanvasEdge[] } {
  const byId = new Map(model.nodes.map((n) => [n.id, n]));
  const signals = inferSignals(model);

  // Handles: from edges (source handle on the right, target on the left) plus catalog defaults.
  const handles = new Map<string, PortHandle[]>();
  const addHandle = (nodeId: string, name: string, side: 'left' | 'right', connected: boolean) => {
    const list = handles.get(nodeId) ?? [];
    const id = handleId(name, side);
    const h = list.find((x) => x.id === id);
    if (h) h.connected ||= connected;
    else list.push({ id, label: handleLabel(name), side, connected });
    handles.set(nodeId, list);
  };
  for (const n of model.nodes) {
    handles.set(n.id, []);
    for (const h of catalogHandles(n, catalog)) addHandle(n.id, h.name, h.side, false);
  }
  for (const e of model.edges) {
    addHandle(e.source, e.sourceHandle, 'right', true);
    addHandle(e.target, e.targetHandle, 'left', true);
  }

  const problemCount = new Map<string, number>();
  for (const p of model.problems) if (p.node) problemCount.set(p.node, (problemCount.get(p.node) ?? 0) + 1);
  const hasError = new Set(model.problems.filter((p) => p.severity === 'error' && p.node).map((p) => p.node!));

  const children = new Map<string, string[]>();
  for (const n of model.nodes) {
    if (n.parent) children.set(n.parent, [...(children.get(n.parent) ?? []), n.id]);
  }
  const isCluster = (id: string) => byId.get(id)?.kind === 'declare';

  // Layout, bottom-up: each declare's children are laid out on their own, and
  // the declare then takes part in its parent's layout as one fixed-size box.
  const sizes = new Map<string, { width: number; height: number }>();
  const rel = new Map<string, { x: number; y: number }>(); // position relative to parent
  const depth = (id: string): number => {
    const p = byId.get(id)?.parent;
    return p ? 1 + depth(p) : 0;
  };
  const topLevel = model.nodes.filter((n) => !n.parent).map((n) => n.id);
  // The child of `container` (or top-level node) that holds node `id`.
  const childOf = (id: string, container: string | undefined): string | undefined => {
    let cur: string | undefined = id;
    while (cur) {
      const p: string | undefined = byId.get(cur)?.parent;
      if (p === container) return cur;
      cur = p;
    }
    return undefined;
  };

  const layoutLevel = (container: string | undefined, ids: string[]) => {
    for (const id of ids) {
      if (isCluster(id)) layoutLevel(id, children.get(id) ?? []);
      else sizes.set(id, nodeSize(byId.get(id)!, handles.get(id)!));
    }
    const g = new dagre.graphlib.Graph({ multigraph: true });
    g.setGraph({ rankdir: 'LR', nodesep: 26, ranksep: 80, edgesep: 12, marginx: 0, marginy: 0 });
    g.setDefaultEdgeLabel(() => ({}));
    for (const id of ids) g.setNode(id, { ...sizes.get(id)! });
    for (const e of model.edges) {
      const a = childOf(e.source, container);
      const b = childOf(e.target, container);
      if (a && b && a !== b) g.setEdge(a, b, {}, e.id);
    }
    dagre.layout(g);
    let maxX = 0;
    let maxY = 0;
    const offX = container ? SIZE.declarePad : 0;
    const offY = container ? SIZE.declarePad + SIZE.declareHeader : 0;
    for (const id of ids) {
      const p = g.node(id);
      const s = sizes.get(id)!;
      const x = p.x - s.width / 2 + offX;
      const y = p.y - s.height / 2 + offY;
      rel.set(id, { x, y });
      maxX = Math.max(maxX, x + s.width);
      maxY = Math.max(maxY, y + s.height);
    }
    if (container) {
      sizes.set(container, {
        width: Math.max(maxX + SIZE.declarePad, 300),
        height: Math.max(maxY + SIZE.declarePad, SIZE.declareHeader + 2 * SIZE.declarePad + 60),
      });
    }
  };
  layoutLevel(undefined, topLevel);
  packComponents(topLevel, model, rel, sizes, (id) => childOf(id, undefined));

  // Known positions win; then containers grow (or move) to hold their children.
  for (const n of model.nodes) {
    const p = positions.get(n.id);
    if (p) rel.set(n.id, { ...p });
  }
  const fit = (container: string) => {
    const kids = children.get(container) ?? [];
    for (const k of kids) if (isCluster(k)) fit(k);
    if (kids.length === 0) return;
    const minX = Math.min(...kids.map((k) => rel.get(k)!.x));
    const minY = Math.min(...kids.map((k) => rel.get(k)!.y));
    const dx = Math.min(0, minX - SIZE.declarePad);
    const dy = Math.min(0, minY - SIZE.declarePad - SIZE.declareHeader);
    if (dx < 0 || dy < 0) {
      // A child moved above/left of the container: shift the container instead.
      for (const k of kids) {
        const p = rel.get(k)!;
        rel.set(k, { x: p.x - dx, y: p.y - dy });
      }
      const c = rel.get(container)!;
      rel.set(container, { x: c.x + dx, y: c.y + dy });
    }
    const maxX = Math.max(...kids.map((k) => rel.get(k)!.x + sizes.get(k)!.width));
    const maxY = Math.max(...kids.map((k) => rel.get(k)!.y + sizes.get(k)!.height));
    sizes.set(container, { width: Math.max(260, maxX + SIZE.declarePad), height: maxY + SIZE.declarePad });
  };
  for (const id of topLevel) if (isCluster(id)) fit(id);

  const nodes: CanvasNode[] = [...model.nodes]
    .sort((a, b) => depth(a.id) - depth(b.id)) // parents before children
    .map((n) => {
      const b = { ...rel.get(n.id)!, ...sizes.get(n.id)! };
      const cluster = isCluster(n.id);
      const type =
        cluster ? 'declare' : n.kind === 'argument' || n.kind === 'export' ? 'port' : n.kind === 'component' ? 'component' : 'small';
      return {
        id: n.id,
        type,
        position: { x: b.x, y: b.y },
        parentId: n.parent,
        extent: undefined,
        width: b.width,
        height: b.height,
        style: { width: b.width, height: b.height },
        draggable: true,
        connectable: editable,
        deletable: false,
        zIndex: cluster ? -1 : 0,
        data: {
          node: n,
          handles: handles.get(n.id)!,
          stage: inferPipelineStage(n.component),
          signals: signals.get(n.id) ?? [SignalKind.Other],
          problems: problemCount.get(n.id) ?? 0,
          problemLevel: hasError.has(n.id) ? 'error' : 'warning',
          childCount: children.get(n.id)?.length ?? 0,
        },
      } satisfies CanvasNode;
    });

  const edges: CanvasEdge[] = model.edges.map((e) => {
    let signal = inferEdgeSignals(e.attr, byId.get(e.exporter)?.component)[0] as SignalKind;
    if (signal === SignalKind.Other) signal = (signals.get(e.exporter) ?? signals.get(e.holder) ?? [SignalKind.Other])[0];
    return {
      id: e.id,
      source: e.source,
      target: e.target,
      sourceHandle: handleId(e.sourceHandle, 'right'),
      targetHandle: handleId(e.targetHandle, 'left'),
      data: { signal, expr: !!e.expr, holder: e.holder, attr: e.attr, index: e.index },
      zIndex: 1,
    };
  });

  return { nodes, edges };
}

/**
 * Dagre stacks unconnected parts of the top level in one tall column. Split
 * the top level into connected groups and pack them in rows instead, keeping
 * each group's internal layout.
 */
function packComponents(
  ids: string[],
  model: Model,
  rel: Map<string, { x: number; y: number }>,
  sizes: Map<string, { width: number; height: number }>,
  top: (id: string) => string | undefined,
) {
  const parent = new Map(ids.map((id) => [id, id]));
  const find = (x: string): string => (parent.get(x) === x ? x : find(parent.get(x)!));
  for (const e of model.edges) {
    const a = top(e.source);
    const b = top(e.target);
    if (a && b) parent.set(find(a), find(b));
  }
  const groups = new Map<string, string[]>();
  for (const id of ids) groups.set(find(id), [...(groups.get(find(id)) ?? []), id]);
  if (groups.size < 2) return;

  const boxes = [...groups.values()].map((members) => {
    const xs = members.map((m) => rel.get(m)!.x);
    const ys = members.map((m) => rel.get(m)!.y);
    const x0 = Math.min(...xs);
    const y0 = Math.min(...ys);
    const x1 = Math.max(...members.map((m) => rel.get(m)!.x + sizes.get(m)!.width));
    const y1 = Math.max(...members.map((m) => rel.get(m)!.y + sizes.get(m)!.height));
    return { members, x0, y0, w: x1 - x0, h: y1 - y0 };
  });
  // Biggest first; aim for a landscape canvas.
  boxes.sort((a, b) => b.w * b.h - a.w * a.h);
  const area = boxes.reduce((s, b) => s + (b.w + 60) * (b.h + 60), 0);
  const rowWidth = Math.max(boxes[0].w, Math.sqrt(area * 1.8));
  let x = 0;
  let y = 0;
  let rowH = 0;
  for (const b of boxes) {
    if (x > 0 && x + b.w > rowWidth) {
      x = 0;
      y += rowH + 60;
      rowH = 0;
    }
    for (const m of b.members) {
      const p = rel.get(m)!;
      rel.set(m, { x: p.x - b.x0 + x, y: p.y - b.y0 + y });
    }
    x += b.w + 60;
    rowH = Math.max(rowH, b.h);
  }
}
