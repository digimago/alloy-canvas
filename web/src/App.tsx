import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Background,
  BackgroundVariant,
  Controls,
  MiniMap,
  Panel,
  ReactFlow,
  ReactFlowProvider,
  useNodesState,
  useReactFlow,
  type Connection,
  type EdgeMouseHandler,
  type IsValidConnection,
  type NodeMouseHandler,
  type OnNodeDrag,
} from '@xyflow/react';
import { darkTheme, getSignalColor, lightTheme } from '@grafana/alloy-pipeline-graph';
import { createEntry, currentProject, deleteEntry, fetchExpanded, deleteReferences, type Reference, renameEntry, fetchCatalog, fetchGit, fetchProject, fetchProjects, type ProjectInfo, parseAttrPath, validate, type Catalog, type GitStatus, type Model, type Op, type Pos, type Problem, type Project, type Validation } from './api';
import { DeployDialog } from './DeployDialog';
import { RegexTester } from './RegexTester';
import { PipelineRunner } from './PipelineRunner';
import { liveTarget, type RegexAt } from './regex';
import { buildGraph, type CanvasEdge, type CanvasNode } from './graph';
import { nodeTypes, ThemeContext } from './nodes';
import { CodePanel } from './CodePanel';
import { Inspector } from './Inspector';
import { Palette, DRAG_TYPE, dragging } from './Palette';
import { insertOps, insertPlan } from './insert';
import { DeprecationSummary, isDeprecation } from './Deprecations';
import { loadStdlib } from './stdlib';
import { loadRelabel } from './relabel';
import { useEditor, type Editor } from './store';
import { connectionProblem, connInfo } from './types';

const CODE_KEY = 'alloy-canvas.codeOpen';
const SIDE_KEY = 'alloy-canvas.sideTab';
const INSPECTOR_KEY = 'alloy-canvas.inspectorWidth';
const INSPECTOR_W = 400;
// The canvas keeps at least this much room when the inspector is widened.
const MIN_CANVAS = 240;

/** A drag handle on the left edge of a panel to the right of the canvas. Double-click resets it. */
function SideResizer({ width, onWidth }: { width: number; onWidth: (w: number, done: boolean) => void }) {
  const [dragging, setDragging] = useState(false);
  const start = (e: React.PointerEvent) => {
    if (e.button !== 0) return;
    e.preventDefault();
    const main = (e.currentTarget as HTMLElement).closest('.main')!;
    const side = main.querySelector('.sidebar')?.getBoundingClientRect().width ?? 0;
    const max = main.getBoundingClientRect().width - side - MIN_CANVAS;
    const startX = e.clientX;
    let w = width;
    setDragging(true);
    document.body.classList.add('col-resizing');
    const move = (ev: PointerEvent) => {
      w = Math.round(Math.max(300, Math.min(max, width + startX - ev.clientX)));
      onWidth(w, false);
    };
    const up = () => {
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', up);
      setDragging(false);
      document.body.classList.remove('col-resizing');
      onWidth(w, true);
    };
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', up);
  };
  return (
    <div className={`side-resize ${dragging ? 'dragging' : ''}`}>
      <div
        className="code-resize"
        onPointerDown={start}
        onDoubleClick={() => onWidth(INSPECTOR_W, true)}
        title="Drag to resize, double-click to reset"
      />
    </div>
  );
}

function useDark() {
  const q = window.matchMedia('(prefers-color-scheme: dark)');
  const [dark, setDark] = useState(q.matches);
  useEffect(() => {
    const f = (e: MediaQueryListEvent) => setDark(e.matches);
    q.addEventListener('change', f);
    return () => q.removeEventListener('change', f);
  }, [q]);
  return dark;
}

function pathFromHash() {
  return new URLSearchParams(window.location.hash.slice(1)).get('open');
}

const inField = (t: EventTarget | null) => !!(t as HTMLElement | null)?.closest?.('input, textarea, select, .cm-editor');

// ---------- file tree ----------

interface TreeDir { name: string; path: string; dirs: TreeDir[]; files: string[] }

function buildTree(files: string[], dirs: string[]): TreeDir {
  const root: TreeDir = { name: '', path: '.', dirs: [], files: [] };
  // Folders first (also the ones without .alloy files), then the files in them.
  for (const f of [...dirs.map((d) => d + '/'), ...files]) {
    const parts = f.split('/');
    let d = root;
    for (let i = 0; i < parts.length - 1; i++) {
      const p = parts.slice(0, i + 1).join('/');
      let next = d.dirs.find((x) => x.path === p);
      if (!next) {
        next = { name: parts[i], path: p, dirs: [], files: [] };
        d.dirs.push(next);
      }
      d = next;
    }
    if (!f.endsWith('/')) d.files.push(f);
  }
  return root;
}

interface TreeActions {
  /** Rename or move; resolves to an error message, or null when done. */
  rename: (from: string, to: string) => Promise<string | null>;
  remove: (path: string, folder: boolean) => void;
}

/** Inline rename of a tree entry: the whole path can be edited, to move it. */
function RenameRow({ path, indent, actions, onDone }: { path: string; indent: number; actions: TreeActions; onDone: () => void }) {
  const [value, setValue] = useState(path);
  const [err, setErr] = useState('');
  return (
    <form
      className="tree-rename"
      style={{ paddingLeft: indent }}
      onSubmit={(e) => {
        e.preventDefault();
        if (value.trim() === path) return onDone();
        void actions.rename(path, value).then((m) => (m ? setErr(m) : onDone()));
      }}
    >
      <input
        autoFocus
        className="mono"
        value={value}
        aria-label={`New name for ${path}`}
        onChange={(e) => setValue(e.target.value)}
        onKeyDown={(e) => e.key === 'Escape' && onDone()}
        onFocus={(e) => {
          // Select the name without the folder and the extension.
          const start = path.lastIndexOf('/') + 1;
          const end = path.endsWith('.alloy') ? path.length - 6 : path.length;
          e.currentTarget.setSelectionRange(start, end);
        }}
      />
      {err && <div className="new-entry-err">{err}</div>}
    </form>
  );
}

function RowActions({ path, folder, actions, onRename }: { path: string; folder: boolean; actions: TreeActions; onRename: () => void }) {
  return (
    <span className="tree-actions">
      <button onClick={onRename} title={`Rename or move ${path}`} aria-label={`Rename ${path}`}>
        ✎
      </button>
      <button onClick={() => actions.remove(path, folder)} title={`Delete ${path}`} aria-label={`Delete ${path}`}>
        🗑
      </button>
    </span>
  );
}

function Tree({ dir, opened, onOpen, actions, depth = 0 }: { dir: TreeDir; opened: string; onOpen: (p: string) => void; actions: TreeActions | null; depth?: number }) {
  const [collapsed, setCollapsed] = useState(depth > 0 && !opened.startsWith(dir.path));
  const [renaming, setRenaming] = useState<string | null>(null);
  return (
    <div>
      {depth > 0 &&
        (renaming === dir.path && actions ? (
          <RenameRow path={dir.path} indent={depth * 12 - 4} actions={actions} onDone={() => setRenaming(null)} />
        ) : (
          <div className={`tree-row ${opened === dir.path ? 'active' : ''}`} style={{ paddingLeft: depth * 12 - 4 }}>
            <button className="caret-btn" onClick={() => setCollapsed(!collapsed)}>
              {collapsed ? '▸' : '▾'}
            </button>
            <button className="tree-name" onClick={() => onOpen(dir.path)} title={`Open all files in ${dir.path}`}>
              {dir.name}/
            </button>
            {actions && <RowActions path={dir.path} folder actions={actions} onRename={() => setRenaming(dir.path)} />}
          </div>
        ))}
      {!collapsed && (
        <>
          {dir.dirs.map((d) => (
            <Tree key={d.path} dir={d} opened={opened} onOpen={onOpen} actions={actions} depth={depth + 1} />
          ))}
          {dir.files.map((f) =>
            renaming === f && actions ? (
              <RenameRow key={f} path={f} indent={depth * 12 + 18} actions={actions} onDone={() => setRenaming(null)} />
            ) : (
              <div key={f} className={`tree-row ${opened === f ? 'active' : ''}`} style={{ paddingLeft: depth * 12 + 18 }}>
                <button className="tree-name file" onClick={() => onOpen(f)}>
                  {f.split('/').pop()}
                </button>
                {actions && <RowActions path={f} folder={false} actions={actions} onRename={() => setRenaming(f)} />}
              </div>
            ),
          )}
        </>
      )}
    </div>
  );
}

/** Inline form to create a .alloy file or a folder. */
function NewEntry({ base, readOnly, onCreated }: { base: string; readOnly: boolean; onCreated: (path: string, kind: 'file' | 'folder') => void }) {
  const [kind, setKind] = useState<'file' | 'folder' | null>(null);
  const [name, setName] = useState('');
  const [err, setErr] = useState('');
  const start = (k: 'file' | 'folder') => {
    setKind(k);
    setName(base && base !== '.' ? base + '/' : '');
    setErr('');
  };
  const submit = async () => {
    if (!kind) return;
    try {
      const r = await createEntry(name, kind);
      setKind(null);
      onCreated(r.path, kind);
    } catch (e) {
      setErr((e as Error).message);
    }
  };
  if (readOnly) return null;
  return (
    <div className="new-entry">
      {kind ? (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void submit();
          }}
        >
          <input
            autoFocus
            className="mono"
            value={name}
            placeholder={kind === 'file' ? 'folder/name.alloy' : 'folder/name'}
            onChange={(e) => setName(e.target.value)}
            onKeyDown={(e) => e.key === 'Escape' && setKind(null)}
            aria-label={kind === 'file' ? 'New file name' : 'New folder name'}
          />
          <div className="new-entry-row">
            <button className="btn btn-primary" type="submit" disabled={!name.trim() || name.endsWith('/')}>
              Create {kind}
            </button>
            <button className="btn" type="button" onClick={() => setKind(null)}>
              Cancel
            </button>
          </div>
          {err && <div className="new-entry-err">{err}</div>}
        </form>
      ) : (
        <div className="new-entry-row">
          <button className="btn" onClick={() => start('file')} title="New .alloy file">
            + File
          </button>
          <button className="btn" onClick={() => start('folder')} title="New folder">
            + Folder
          </button>
        </div>
      )}
    </div>
  );
}

/** Shown when the workspace holds several projects and none is chosen. */
function ProjectChooser({ projects, missing }: { projects: ProjectInfo[]; missing: boolean }) {
  return (
    <div className="chooser">
      <h1>Choose a project</h1>
      {missing && <p className="muted">The project in the link is not in this workspace.</p>}
      <ul>
        {projects.map((p) => (
          <li key={p.id}>
            <a className="mono" href={`#${new URLSearchParams({ p: p.id })}`} onClick={() => setTimeout(() => window.location.reload())}>
              {p.name}
            </a>
            {!p.git && <span className="muted small"> not a git repository</span>}
          </li>
        ))}
      </ul>
    </div>
  );
}

function switchProject(id: string) {
  window.location.hash = new URLSearchParams({ p: id }).toString();
  window.location.reload();
}

// ---------- canvas ----------

interface CanvasProps {
  model: Model;
  catalog: Catalog;
  editor: Editor;
  editable: boolean;
  selectedId: string | null;
  selectedEdge: string | null;
  onSelect: (id: string | null) => void;
  onSelectEdge: (id: string | null) => void;
  onAddAt: (component: string, pos: Pos | null, container: string | null) => void;
  /** Puts a component from the palette on a connection, between its two ends. */
  onInsert?: (component: string, edge: string, pos: Pos) => void;
  dark: boolean;
  /** Positions of a view whose layout is not saved (the expanded view). */
  positions?: React.MutableRefObject<Map<string, Pos>>;
}

/**
 * The connection under a point on the screen, within its wide hit area. Measured on the
 * paths themselves: xyflow's edge SVG keeps the browser's default 300×150 box, and during
 * a drag Chrome's hit test (elementsFromPoint) misses edges drawn outside it.
 */
function edgeAt(x: number, y: number): string | null {
  if (document.elementsFromPoint(x, y).some((el) => el.closest('.react-flow__node:not(.react-flow__node-declare)'))) return null;
  for (const hit of document.querySelectorAll<SVGPathElement>('.react-flow__edge .react-flow__edge-interaction')) {
    const m = hit.getScreenCTM();
    if (!m) continue;
    const p = new DOMPoint(x, y).matrixTransform(m.inverse());
    if (hit.isPointInStroke(p)) return hit.closest('.react-flow__edge')?.getAttribute('data-id') ?? null;
  }
  return null;
}

function Canvas({ model, catalog, editor, editable, selectedId, selectedEdge, onSelect, onSelectEdge, onAddAt, onInsert, dark, positions: ownPositions }: CanvasProps) {
  const [layoutVersion, setLayoutVersion] = useState(0);
  const positions = ownPositions ?? editor.positions;
  const graph = useMemo(
    () => buildGraph(model, catalog, positions.current, editable),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [model, catalog, editable, layoutVersion],
  );
  const [nodes, setNodes, onNodesChange] = useNodesState<CanvasNode>(graph.nodes);
  const flow = useReactFlow();
  const theme = dark ? darkTheme : lightTheme;
  const [fitted, setFitted] = useState(false);
  // A component dragged from the palette over the canvas, the connections it
  // fits into, and the connection under the pointer.
  const [dragged, setDragged] = useState<string | null>(null);
  const [overEdge, setOverEdge] = useState<string | null>(null);
  const fits = useMemo(() => {
    const out = new Set<string>();
    if (!dragged || !catalog || !onInsert) return out;
    for (const e of model.edges) if (insertPlan(dragged, e, model, catalog)) out.add(e.id);
    return out;
  }, [dragged, model, catalog, onInsert]);
  // Checked in the drag events themselves: state set in one event is not there yet in the next.
  const fitsNow = useCallback(
    (component: string | null, edgeId: string) => {
      const e = model.edges.find((x) => x.id === edgeId);
      return !!(component && e && catalog && onInsert && insertPlan(component, e, model, catalog));
    },
    [model, catalog, onInsert],
  );
  useEffect(() => {
    const end = () => {
      setDragged(null);
      setOverEdge(null);
    };
    window.addEventListener('palette-drag-end', end);
    return () => window.removeEventListener('palette-drag-end', end);
  }, []);

  useEffect(() => {
    // Remember where everything is, so later edits do not move existing nodes.
    for (const n of graph.nodes) if (!positions.current.has(n.id)) positions.current.set(n.id, n.position);
    setNodes(graph.nodes.map((n) => ({ ...n, selected: n.id === selectedId })));
    // Fit once, when there is something to fit (xyflow would otherwise queue
    // the fit and zoom in on the first node dropped on an empty canvas).
    if (!fitted && graph.nodes.length > 0) {
      requestAnimationFrame(() => flow.fitView({ padding: 0.12, duration: 0, maxZoom: 1.1 }));
      setFitted(true);
    } else if (!fitted) {
      setFitted(true);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [graph]);

  useEffect(() => {
    setNodes((ns) => ns.map((n) => (n.selected === (n.id === selectedId) ? n : { ...n, selected: n.id === selectedId })));
    if (!selectedId) return;
    const n = flow.getInternalNode(selectedId);
    if (!n) return;
    const vp = flow.getViewport();
    const w = n.measured.width ?? 0;
    const { x, y } = n.internals.positionAbsolute;
    // Pan only if the node is not in the visible part (left of the code panel).
    const el = document.querySelector('.canvas')!.getBoundingClientRect();
    const panel = document.querySelector('.code-panel.open')?.getBoundingClientRect();
    const visibleW = panel ? panel.left - el.left : el.width;
    // The code panel covers (nearly) all of the canvas: nothing to pan into view.
    if (visibleW < 120) return;
    const sx = x * vp.zoom + vp.x;
    const sy = y * vp.zoom + vp.y;
    if (sx < 0 || sy < 0 || sx + w * vp.zoom > visibleW || sy > el.height - 40) {
      const zoom = Math.max(vp.zoom, 0.8);
      flow.setCenter(x + w / 2 + (el.width - visibleW) / 2 / zoom, y + 40, { zoom, duration: 250 });
    }
  }, [selectedId, setNodes, flow]);

  const edges: CanvasEdge[] = useMemo(
    () =>
      graph.edges.map((e) => {
        const color = getSignalColor(e.data!.signal, theme);
        if (dragged) {
          // While a component is dragged: show where it can go in between.
          const fit = fits.has(e.id);
          const over = e.id === overEdge;
          return {
            ...e,
            selected: false,
            className: fit ? (over ? 'drop-fit drop-over' : 'drop-fit') : 'drop-nofit',
            style: {
              stroke: color,
              strokeWidth: fit ? (over ? 5 : 3) : 1.4,
              strokeDasharray: fit && !over ? '8 5' : undefined,
              opacity: fit ? 1 : 0.18,
              filter: over && fit ? `drop-shadow(0 0 5px ${color})` : undefined,
            },
            markerEnd: { type: 'arrowclosed', color, width: 16, height: 16 },
          } as CanvasEdge;
        }
        const touches = !selectedId || e.source === selectedId || e.target === selectedId;
        const isSel = e.id === selectedEdge;
        return {
          ...e,
          selected: isSel,
          style: {
            stroke: color,
            strokeWidth: isSel ? 3.4 : touches && selectedId ? 2.6 : 1.8,
            strokeDasharray: e.data!.expr ? '6 4' : undefined,
            opacity: touches || isSel ? 1 : 0.25,
            filter: isSel ? `drop-shadow(0 0 3px ${color})` : undefined,
          },
          markerEnd: { type: 'arrowclosed', color, width: 16, height: 16 },
        } as CanvasEdge;
      }),
    [graph, selectedId, selectedEdge, theme, dragged, fits, overEdge],
  );

  const onNodeClick: NodeMouseHandler<CanvasNode> = useCallback(
    (_, n) => {
      onSelectEdge(null);
      onSelect(n.id);
    },
    [onSelect, onSelectEdge],
  );
  const onEdgeClick: EdgeMouseHandler<CanvasEdge> = useCallback(
    (_, e) => {
      onSelect(null);
      onSelectEdge(e.id);
    },
    [onSelect, onSelectEdge],
  );

  const onNodeDragStop: OnNodeDrag<CanvasNode> = useCallback(
    (_, __, dragged) => {
      if (ownPositions) for (const n of dragged) ownPositions.current.set(n.id, n.position);
      else editor.savePositions(dragged.map((n) => ({ id: n.id, file: n.data.node.file, pos: { x: Math.round(n.position.x), y: Math.round(n.position.y) } })));
      setLayoutVersion((v) => v + 1); // let containers grow around moved children
    },
    [editor, ownPositions],
  );

  const isValidConnection: IsValidConnection = useCallback(
    (c) => connectionProblem(connInfo(c.source, c.sourceHandle ?? null, c.target, c.targetHandle ?? null), model, catalog) === null,
    [model, catalog],
  );

  const onConnect = useCallback(
    (c: Connection) => {
      const ci = connInfo(c.source, c.sourceHandle, c.target, c.targetHandle);
      const problem = connectionProblem(ci, model, catalog);
      if (problem || !ci) {
        editor.notify(problem ?? 'Cannot connect these.');
        return;
      }
      const exporter = model.nodes.find((n) => n.id === ci.exporter)!;
      const { path, name } = parseAttrPath(ci.attr);
      void editor.apply([{ op: 'connect', node: ci.holder, path, name, ref: `${exporter.ref}.${ci.export}` }]);
    },
    [model, catalog, editor],
  );

  const onDrop = useCallback(
    (e: React.DragEvent) => {
      const name = e.dataTransfer.getData(DRAG_TYPE);
      setDragged(null);
      setOverEdge(null);
      if (!name) return;
      e.preventDefault();
      const p = flow.screenToFlowPosition({ x: e.clientX, y: e.clientY });
      const edge = edgeAt(e.clientX, e.clientY);
      if (edge && onInsert) {
        // On a connection: in between, if it fits (dragover refused it otherwise).
        if (fitsNow(name, edge)) {
          // Inside a declare, positions are relative to it.
          const holder = model.nodes.find((n) => n.id === model.edges.find((x) => x.id === edge)?.holder);
          const parent = holder?.parent ? flow.getInternalNode(holder.parent) : undefined;
          const origin = parent ? parent.internals.positionAbsolute : { x: 0, y: 0 };
          onInsert(name, edge, { x: Math.round(p.x - origin.x - 20), y: Math.round(p.y - origin.y - 20) });
        }
        return;
      }
      // The innermost declare under the pointer (nested ones are drawn on top).
      const el = document
        .elementsFromPoint(e.clientX, e.clientY)
        .find((x) => x.classList.contains('react-flow__node-declare')) as HTMLElement | undefined;
      const hit = el?.dataset.id ? flow.getInternalNode(el.dataset.id) : undefined;
      const origin = hit ? hit.internals.positionAbsolute : { x: 0, y: 0 };
      onAddAt(name, { x: Math.round(p.x - origin.x - 20), y: Math.round(p.y - origin.y - 20) }, hit?.id ?? null);
    },
    [flow, onAddAt, onInsert, fitsNow, model],
  );

  return (
    <ThemeContext.Provider value={theme}>
      <ReactFlow
        className="canvas"
        nodes={nodes}
        edges={edges}
        nodeTypes={nodeTypes}
        onNodesChange={onNodesChange}
        onNodeClick={onNodeClick}
        onEdgeClick={onEdgeClick}
        onNodeDragStop={onNodeDragStop}
        onPaneClick={() => {
          onSelect(null);
          onSelectEdge(null);
        }}
        onConnect={onConnect}
        isValidConnection={isValidConnection}
        nodesConnectable={editable}
        nodesDraggable
        deleteKeyCode={null}
        onDragOver={(e) => {
          if (!editable || !e.dataTransfer.types.includes(DRAG_TYPE)) return;
          if (dragged !== dragging.component) setDragged(dragging.component);
          const edge = onInsert ? edgeAt(e.clientX, e.clientY) : null;
          if (edge !== overEdge) setOverEdge(edge);
          // Over a connection it does not fit into: no drop there.
          if (edge && !fitsNow(dragging.component, edge)) {
            e.dataTransfer.dropEffect = 'none';
            return;
          }
          e.preventDefault();
          e.dataTransfer.dropEffect = 'copy';
        }}
        onDragLeave={(e) => {
          // Left the canvas (not just moved onto a child element).
          if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
            setDragged(null);
            setOverEdge(null);
          }
        }}
        onDrop={editable ? onDrop : undefined}
        minZoom={0.1}
        maxZoom={2}
        colorMode={dark ? 'dark' : 'light'}
        proOptions={{ hideAttribution: true }}
        connectionRadius={28}
      >
        <Background variant={BackgroundVariant.Dots} gap={20} size={1} />
        <Controls showInteractive={false} position="bottom-left" />
        <MiniMap pannable zoomable position="bottom-right" nodeStrokeWidth={2} />
        {dragged && onInsert && (
          <Panel position="top-center" className="drop-hint" aria-live="polite">
            {overEdge && !fits.has(overEdge)
              ? `${dragged} does not fit into this connection.`
              : fits.size > 0
                ? `Drop on a highlighted connection to put ${dragged} in between, or anywhere else to add it.`
                : `${dragged} fits into none of these connections: drop it anywhere to add it.`}
          </Panel>
        )}
      </ReactFlow>
    </ThemeContext.Provider>
  );
}

// ---------- dialogs ----------

interface Confirm {
  title: string;
  text: string;
  list?: string[];
  actions: { label: string; kind?: 'danger' | 'primary'; run: () => void }[];
}

function ConfirmDialog({ confirm, onClose }: { confirm: Confirm; onClose: () => void }) {
  useEffect(() => {
    const f = (e: KeyboardEvent) => e.key === 'Escape' && onClose();
    window.addEventListener('keydown', f);
    return () => window.removeEventListener('keydown', f);
  }, [onClose]);
  return (
    <div className="modal-back" onClick={onClose}>
      <div className="modal" role="dialog" aria-modal="true" onClick={(e) => e.stopPropagation()}>
        <div className="modal-title">{confirm.title}</div>
        <div className="modal-text">{confirm.text}</div>
        {confirm.list && (
          <ul className="modal-list">
            {confirm.list.map((x) => (
              <li key={x}>{x}</li>
            ))}
          </ul>
        )}
        <div className="modal-actions">
          <button className="btn" onClick={onClose}>
            Cancel
          </button>
          {confirm.actions.map((a) => (
            <button
              key={a.label}
              className={`btn ${a.kind === 'danger' ? 'btn-danger' : a.kind === 'primary' ? 'btn-primary' : ''}`}
              onClick={() => {
                onClose();
                a.run();
              }}
            >
              {a.label}
            </button>
          ))}
        </div>
      </div>
    </div>
  );
}

// ---------- app ----------

export function App() {
  const dark = useDark();
  const [project, setProject] = useState<Project | null>(null);
  const [catalog, setCatalog] = useState<Catalog | null>(null);
  const [opened, setOpened] = useState<string>(pathFromHash() ?? '');
  const editor = useEditor(opened);
  const { model, canvasModel, frozen } = editor;
  const [loadError, setLoadError] = useState<string | null>(null);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [selectedEdge, setSelectedEdge] = useState<string | null>(null);
  const [codeOpen, setCodeOpen] = useState(() => localStorage.getItem(CODE_KEY) === '1');
  // The Test tab of the code panel: the regex tester on a field, or a sample
  // run through a loki.process block. The sample is kept in memory only.
  const [tester, setTester] = useState<{ kind: 'regex'; at: RegexAt } | { kind: 'run'; node: string } | null>(null);
  const [testActive, setTestActive] = useState(false);
  const [sample, setSample] = useState('');
  const [sampleLabels, setSampleLabels] = useState('job="sample"');
  const openTester = (t: NonNullable<typeof tester>) => {
    setTester(t);
    setTestActive(true);
    toggleCode(true);
  };
  const closeTester = () => {
    setTester(null);
    setTestActive(false);
  };
  const [inspectorW, setInspectorW] = useState(() => Number(localStorage.getItem(INSPECTOR_KEY)) || INSPECTOR_W);
  const resizeInspector = useCallback((w: number, done: boolean) => {
    setInspectorW(w);
    if (done) localStorage.setItem(INSPECTOR_KEY, String(w));
  }, []);
  const [sideTab, setSideTab] = useState<'files' | 'components'>(() => (localStorage.getItem(SIDE_KEY) as 'files' | 'components') || 'files');
  const [showProblems, setShowProblems] = useState(false);
  const [confirm, setConfirm] = useState<Confirm | null>(null);
  // The last check, valid only for the files as they were (editor.version).
  const [check, setCheck] = useState<{ v: Validation; version: number } | null>(null);
  const [checking, setChecking] = useState(false);
  const [git, setGit] = useState<GitStatus | null>(null);
  const [deployOpen, setDeployOpen] = useState(false);
  const [reveal, setReveal] = useState<{ file: string; from: number; seq: number } | null>(null);

  // The expanded view: the pipeline as Alloy runs it, modules opened up (read-only).
  const [expand, setExpand] = useState(() => new URLSearchParams(window.location.hash.slice(1)).get('view') === 'expanded');
  const [expandedModel, setExpandedModel] = useState<Model | null>(null);
  const expandedPositions = useRef(new Map<string, Pos>());
  useEffect(() => {
    if (!expand || !opened || !model) return setExpandedModel(null);
    let stale = false;
    fetchExpanded(opened)
      .then((m) => !stale && setExpandedModel(m))
      .catch((e) => editor.notify((e as Error).message));
    return () => {
      stale = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [expand, opened, model]);
  useEffect(() => {
    expandedPositions.current = new Map();
  }, [opened]);
  const viewModel = expand ? expandedModel : model;

  const editable = !!model && !model.readOnly && !frozen && !expand;
  const validation = check && check.version === editor.version ? check.v : null;

  const refreshGit = useCallback(() => {
    fetchGit()
      .then(setGit)
      .catch(() => setGit(null));
  }, []);
  // Git status follows every write (debounced).
  useEffect(() => {
    const t = setTimeout(refreshGit, editor.version === 0 ? 0 : 500);
    return () => clearTimeout(t);
  }, [editor.version, refreshGit]);

  const runCheck = useCallback(async () => {
    setChecking(true);
    const version = editor.version;
    try {
      const v = await validate();
      setCheck({ v, version });
      setShowProblems(true);
    } catch (e) {
      editor.notify((e as Error).message);
    } finally {
      setChecking(false);
    }
  }, [editor]);

  /** Show a problem: select its node, or open its file at its line. */
  const showProblem = useCallback(
    (p: Problem) => {
      setShowProblems(false);
      if (p.node && model?.nodes.some((n) => n.id === p.node)) {
        setSelectedEdge(null);
        setSelectedId(p.node);
        toggleCode(true);
        return;
      }
      if (!p.file) return;
      if (!model?.files.some((f) => f.path === p.file)) setOpened(p.file);
      setReveal({ file: p.file, from: p.range.from, seq: Date.now() });
      toggleCode(true);
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [model],
  );

  const [projects, setProjects] = useState<ProjectInfo[] | null>(null);
  const [choose, setChoose] = useState<'pick' | 'missing' | null>(null);

  useEffect(() => {
    fetchProjects()
      .then(({ projects: list }) => {
        setProjects(list);
        if (!list.some((p) => p.id === currentProject) && (currentProject || list.length > 1)) {
          setChoose(currentProject ? 'missing' : 'pick');
          throw null; // nothing to load until a project is chosen
        }
        return Promise.all([fetchProject(), fetchCatalog(), loadStdlib().catch(() => undefined), loadRelabel().catch(() => undefined)]);
      })
      .then(([p, c]) => {
        setProject(p);
        setCatalog(c);
        if (!pathFromHash() && p.files.length > 0) {
          const first = p.files[0];
          setOpened(first.includes('/') ? first.slice(0, first.lastIndexOf('/')) : first);
        }
      })
      .catch((e) => e && setLoadError(String(e.message ?? e)));
  }, []);

  const refreshProject = useCallback(() => fetchProject().then(setProject), []);

  // Renamed or deleted files: follow the opened path, and forget undo (it names the old files).
  const afterFileChange = useCallback(
    async (from: string, to: string | null) => {
      await refreshProject();
      const hit = opened === from || opened.startsWith(from + '/');
      if (hit && to) setOpened(to + opened.slice(from.length));
      else if (hit) setOpened(from.includes('/') ? from.slice(0, from.lastIndexOf('/')) : '.');
      else await editor.reset();
    },
    [opened, refreshProject, editor],
  );

  useEffect(() => {
    if (!opened) return;
    const h = new URLSearchParams(currentProject ? { p: currentProject, open: opened } : { open: opened });
    if (expand) h.set('view', 'expanded');
    window.location.hash = h.toString();
    setSelectedId(null);
    setSelectedEdge(null);
  }, [opened, expand]);

  useEffect(() => {
    const onHash = () => {
      const p = pathFromHash();
      if (p && p !== opened) setOpened(p);
    };
    window.addEventListener('hashchange', onHash);
    return () => window.removeEventListener('hashchange', onHash);
  }, [opened]);

  // Drop the selection when the node is gone (deleted, renamed, undone), in
  // the model on screen: the expanded view has nodes of its own.
  const shownModel = expand ? expandedModel : model;
  useEffect(() => {
    if (selectedId && shownModel && !shownModel.nodes.some((n) => n.id === selectedId)) setSelectedId(null);
    if (selectedEdge && shownModel && !shownModel.edges.some((e) => e.id === selectedEdge)) setSelectedEdge(null);
  }, [shownModel, selectedId, selectedEdge]);

  const toggleCode = useCallback((v?: boolean) => {
    setCodeOpen((o) => {
      const next = v ?? !o;
      localStorage.setItem(CODE_KEY, next ? '1' : '0');
      return next;
    });
  }, []);

  const addAt = useCallback(
    async (component: string, pos: Pos | null, container: string | null) => {
      if (!model || !editable) return;
      const lang = component === 'argument' || component === 'export';
      if (lang && !container) return editor.notify(`Drop ${component} into a declare.`);
      if (component === 'declare' && container) return editor.notify('A declare goes at the top level, not inside another declare.');
      let scope: string;
      if (container) {
        scope = model.scopes.find((s) => s.node === container)?.id ?? '';
      } else if (model.files.length === 1) {
        scope = `file:${model.files[0].path}`;
      } else {
        return editor.notify('Drop it into a declare, or open a single file to add at its top level.');
      }
      // A component from an import can only be used where the import is visible.
      const label = component.split('.')[0];
      const imps = model.imports.filter((i) => i.label === label);
      if (imps.length > 0 && !catalog?.has(component)) {
        const file = model.scopes.find((x) => x.id === scope)?.file;
        if (!imps.some((i) => i.scope === scope || i.scope === `file:${file}`)) {
          return editor.notify(`"${label}" is imported in ${imps.map((i) => i.scope.replace(/^file:/, '')).join(', ')}: add ${component} there.`);
        }
      }
      const before = new Set(model.nodes.map((n) => n.id));
      const m = await editor.apply([{ op: 'addBlock', scope, component }]);
      const added = m?.nodes.find((n) => !before.has(n.id) && n.component === component);
      if (!added) return;
      if (pos) editor.savePositions([{ id: added.id, file: added.file, pos }]);
      setSelectedEdge(null);
      setSelectedId(added.id);
    },
    [model, editable, editor, catalog],
  );

  const insertOnEdge = useCallback(
    async (component: string, edgeId: string, pos: Pos) => {
      if (!model || !editable || !catalog) return;
      const edge = model.edges.find((e) => e.id === edgeId);
      const plan = edge && insertPlan(component, edge, model, catalog);
      const ins = edge && plan && insertOps(component, edge, plan, model);
      if (!ins) return editor.notify(`${component} does not fit into this connection.`);
      const m = await editor.apply(ins.ops);
      const added = m?.nodes.find((n) => n.id === ins.id);
      if (!added) return;
      editor.savePositions([{ id: added.id, file: added.file, pos }]);
      setSelectedEdge(null);
      setSelectedId(added.id);
    },
    [model, editable, editor, catalog],
  );

  const deleteNode = useCallback(
    (id: string) => {
      const n = model?.nodes.find((x) => x.id === id);
      if (!n || !model) return;
      const refs = model.edges.filter((e) => e.exporter === id && e.holder !== id && !e.expr);
      const what = n.label ? `${n.component} "${n.label}"` : n.component;
      if (n.kind === 'declare') {
        setConfirm({
          title: `Delete ${what}?`,
          text: 'This removes the declare and everything in it. Components that use it elsewhere will show as unknown. You can undo this.',
          actions: [{ label: 'Delete', kind: 'danger', run: () => void editor.apply([{ op: 'removeBlock', node: id }]) }],
        });
      } else if (refs.length > 0) {
        setConfirm({
          title: `Delete ${what}?`,
          text: `${refs.length} reference${refs.length > 1 ? 's' : ''} to it will dangle. Remove them too? You can undo either choice.`,
          actions: [
            { label: 'Keep references', run: () => void editor.apply([{ op: 'removeBlock', node: id }]) },
            { label: 'Remove references too', kind: 'danger', run: () => void editor.apply([{ op: 'removeBlock', node: id, removeRefs: true }]) },
          ],
        });
      } else {
        void editor.apply([{ op: 'removeBlock', node: id }]);
      }
    },
    [model, editor],
  );

  const deleteEdge = useCallback(
    (id: string) => {
      const e = model?.edges.find((x) => x.id === id);
      if (!e) return;
      if (e.expr) return editor.notify('This reference is part of an expression: edit it in the code.');
      const { path, name } = parseAttrPath(e.attr);
      void editor.apply([{ op: 'disconnect', node: e.holder, path, name, index: e.index }]);
    },
    [model, editor],
  );

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (confirm) return;
      const mod = e.metaKey || e.ctrlKey;
      if (inField(e.target)) return;
      if (mod && e.key.toLowerCase() === 'z') {
        e.preventDefault();
        void (e.shiftKey ? editor.redo() : editor.undo());
        return;
      }
      if (mod && e.key.toLowerCase() === 'y') {
        e.preventDefault();
        void editor.redo();
        return;
      }
      if (mod || e.altKey) return;
      if ((e.key === 'Delete' || e.key === 'Backspace') && editable) {
        if (selectedEdge) deleteEdge(selectedEdge);
        else if (selectedId) deleteNode(selectedId);
        return;
      }
      if (e.key === 'c' || e.key === 'C') toggleCode();
      if (e.key === 'e' || e.key === 'E') {
        setSelectedId(null);
        setSelectedEdge(null);
        setExpand((v) => !v);
      }
      if (e.key === 'Escape') {
        if (selectedId || selectedEdge) {
          setSelectedId(null);
          setSelectedEdge(null);
        } else toggleCode(false);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [toggleCode, selectedId, selectedEdge, editor, editable, deleteEdge, deleteNode, confirm]);

  const tree = useMemo(() => buildTree(project?.files ?? [], project?.dirs ?? []), [project]);
  const newBase = opened.endsWith('.alloy') ? (opened.includes('/') ? opened.slice(0, opened.lastIndexOf('/')) : '.') : opened;
  const selected = viewModel?.nodes.find((n) => n.id === selectedId) ?? null;
  const errors = model?.problems.filter((p) => p.severity === 'error').length ?? 0;
  const warnings = (model?.problems.length ?? 0) - errors;
  const checkErrors = validation?.problems.filter((p) => p.severity === 'error').length ?? 0;
  const treeActions = useMemo<TreeActions>(
    () => ({
      rename: async (from, to) => {
        try {
          const r = await renameEntry(from, to);
          await afterFileChange(from, r.path);
          refreshGit();
          const paths = r.imports.filter((f) => !f.label.startsWith('check.'));
          if (paths.length) {
            const files = [...new Set(paths.map((f) => f.file))];
            editor.notify(
              `Updated ${paths.length} import path${paths.length === 1 ? '' : 's'} to follow ${r.path}, in ${files.join(', ')}.`,
              'info',
            );
          }
          const envs = r.imports.filter((f) => f.label.startsWith('check.env ')).map((f) => f.label.slice(10));
          if (envs.length)
            editor.notify(
              `Updated ${envs.join(', ')} in alloy-canvas.json for the check run. Change ${envs.length === 1 ? 'it' : 'them'} where Alloy runs too.`,
              'info',
            );
          for (const f of r.notUpdated)
            editor.notify(`${f.label} in ${f.file} loaded what moved, but ${f.reason}: make it load ${f.target}.`);
          return null;
        } catch (e) {
          return (e as Error).message;
        }
      },
      remove: async (path, folder) => {
        let refs: Reference[];
        try {
          refs = await deleteReferences(path);
        } catch (e) {
          editor.notify((e as Error).message);
          return;
        }
        const files = (project?.files ?? []).filter((f) => f === path || f.startsWith(path + '/'));
        const del = (removeRefs: boolean) => () => {
          deleteEntry(path, removeRefs)
            .then(async (r) => {
              await afterFileChange(path, null);
              if (r.removed.length)
                editor.notify(`Removed ${r.removed.length} block${r.removed.length === 1 ? '' : 's'} that used ${path}.`, 'info');
            })
            .then(refreshGit)
            .catch((e) => editor.notify((e as Error).message));
        };
        const what = folder
          ? `The folder and the ${files.length} .alloy file${files.length === 1 ? '' : 's'} in it are removed from disk.`
          : 'The file is removed from disk.';
        const git = ' Committed files stay in git until you deploy the deletion; changes since the last commit are lost.';
        setConfirm(
          refs.length
            ? {
                title: `Delete ${path}${folder ? '/' : ''}?`,
                text: `${what}${git} These blocks in other files use it; removing them also drops the references to them (such as forward_to entries):`,
                list: refs.map((r) => `${r.name} in ${r.file} (${r.why})`),
                actions: [
                  { label: 'Delete only', run: del(false) },
                  { label: `Delete and remove ${refs.length} block${refs.length === 1 ? '' : 's'}`, kind: 'danger', run: del(true) },
                ],
              }
            : {
                title: `Delete ${path}${folder ? '/' : ''}?`,
                text: what + git,
                actions: [{ label: 'Delete', kind: 'danger', run: del(false) }],
              },
        );
      },
    }),
    [project, afterFileChange, refreshGit, editor],
  );

  const deployCount = git ? git.changes.filter((c) => c.deployable).length : 0;
  // Check problems in the shown files, for the code panel (parse errors are in the model already).
  const shownProblems = useMemo(() => {
    if (!model) return [];
    const files = new Set(model.files.map((f) => f.path));
    const extra = (validation?.problems ?? []).filter((p) => files.has(p.file) && !model.problems.some((m) => m.file === p.file && m.message === p.message));
    return [...model.problems, ...extra];
  }, [model, validation]);
  const error = loadError ?? editor.error;

  if (choose && projects) return <ProjectChooser projects={projects} missing={choose === 'missing'} />;

  return (
    <div className={`app ${dark ? 'dark' : 'light'}`}>
      <header className="topbar">
        <div className="brand">
          <span className="logo" />
          alloy-canvas
        </div>
        <div className="crumb mono">
          {projects && projects.length > 1 ? (
            <select className="project-pick mono" value={currentProject || projects[0].id} onChange={(e) => switchProject(e.target.value)} title="Switch project">
              {projects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          ) : (
            project?.name
          )}
          {opened && opened !== '.' && <span className="muted"> / {opened}</span>}
        </div>
        {model?.readOnly && <span className="pill pill-warn" title="The project is mounted or opened read-only">read-only</span>}
        <div className="spacer" />
        <div className="btn-group">
          <button className="btn" disabled={!editor.canUndo} onClick={() => void editor.undo()} title="Undo (⌘Z)">
            ↶ Undo
          </button>
          <button className="btn" disabled={!editor.canRedo} onClick={() => void editor.redo()} title="Redo (⇧⌘Z)">
            ↷ Redo
          </button>
        </div>
        {model && (
          <div className="problems-wrap">
            <button className={`pill ${errors ? 'pill-error' : warnings ? 'pill-warn' : 'pill-ok'}`} onClick={() => setShowProblems(!showProblems)}>
              {errors || warnings ? `${errors} ${errors === 1 ? 'error' : 'errors'} · ${warnings} ${warnings === 1 ? 'warning' : 'warnings'}` : 'No problems'}
            </button>
            {showProblems && (model.problems.length > 0 || validation) && (
              <div className="problems-pop">
                {model.problems.length > 0 && <div className="pop-section">In the open files</div>}
                <DeprecationSummary
                  problems={model.problems.filter(isDeprecation)}
                  where={'in the open files'}
                  editable={editable}
                  onUpdate={() => void editor.apply([...new Set(model.problems.filter(isDeprecation).map((p) => p.file))].map((file) => ({ op: 'updateStdlib' as const, file })))}
                />
                {model.problems.map((p, i) => (
                  <button key={i} className={`problem-row ${p.severity}`} onClick={() => showProblem(p)}>
                    <span className="mono">
                      {p.file.split('/').pop()}:{p.range.line}
                    </span>{' '}
                    {p.message}
                  </button>
                ))}
                {validation && (
                  <>
                    <div className="pop-section">
                      Check of the whole project: {validation.ok ? 'passed' : `${checkErrors} error${checkErrors === 1 ? '' : 's'}`}
                      <span className="muted small"> · {validation.steps.map((st) => `${st.name} ${st.status === 'ok' ? '✓' : st.status === 'failed' ? '✕' : '–'}`).join('  ')}</span>
                    </div>
                    {validation.problems.map((p, i) => (
                      <button key={`v${i}`} className={`problem-row ${p.severity}`} onClick={() => showProblem(p)}>
                        {p.file && (
                          <span className="mono">
                            {p.file}
                            {p.range.line ? `:${p.range.line}` : ''}
                          </span>
                        )}{' '}
                        {p.message}
                      </button>
                    ))}
                  </>
                )}
              </div>
            )}
          </div>
        )}
        {model && (
          <button
            className={`btn ${validation ? (validation.ok ? 'btn-ok' : 'btn-bad') : ''}`}
            onClick={() => void runCheck()}
            disabled={checking}
            title="Check the whole project with Alloy: syntax, alloy validate and the check run from alloy-canvas.json"
          >
            {checking ? 'Checking…' : validation ? (validation.ok ? '✓ Checked' : `✕ Check (${checkErrors})`) : 'Check'}
          </button>
        )}
        {git?.repo && model && (
          <button
            className="btn btn-primary"
            onClick={() => setDeployOpen(true)}
            disabled={model.readOnly}
            title={git.problem ?? `Review, check, commit and push to ${git.remote}/${git.target}`}
          >
            Deploy{deployCount > 0 && <span className="count">{deployCount}</span>}
          </button>
        )}
        <span className="muted small">Alloy {project?.alloy}</span>
        <button
          className={`btn ${expand ? 'btn-on' : ''}`}
          onClick={() => setExpand((v) => !v)}
          title="Show the pipeline as Alloy runs it: every module instance opened up in place, from source to destination (read-only) (E)"
        >
          Expand <kbd>E</kbd>
        </button>
        <button className={`btn ${codeOpen ? 'btn-on' : ''}`} onClick={() => toggleCode()} title="Show the Alloy code (C)">
          {'</>'} Code <kbd>C</kbd>
        </button>
      </header>
      <div className="main" style={{ '--inspector-w': `${inspectorW}px` } as React.CSSProperties}>
        <nav className="sidebar">
          <div className="side-tabs">
            {(['files', 'components'] as const).map((t) => (
              <button
                key={t}
                className={`side-tab ${sideTab === t ? 'active' : ''}`}
                onClick={() => {
                  setSideTab(t);
                  localStorage.setItem(SIDE_KEY, t);
                }}
              >
                {t === 'files' ? 'Files' : 'Components'}
              </button>
            ))}
          </div>
          {sideTab === 'files' ? (
            <>
              <NewEntry
                base={newBase}
                readOnly={!!project?.readOnly}
                onCreated={(path, kind) => {
                  void refreshProject().then(() => {
                    if (kind === 'file') setOpened(path);
                  });
                }}
              />
              <Tree dir={tree} opened={opened} onOpen={setOpened} actions={project?.readOnly ? null : treeActions} />
            </>
          ) : (
            catalog && model && <Palette catalog={catalog} declares={model.declares} imports={model.imports} onAdd={(name) => void addAt(name, null, null)} disabled={!editable} />
          )}
        </nav>
        <section className="stage">
          {error && <div className="error-banner">{error}</div>}
          {frozen && (
            <div className="frozen-banner">
              The code has a syntax error. The canvas shows the last valid version and cannot be edited until it is fixed.
            </div>
          )}
          {expand && !codeOpen && (
            <div className="frozen-banner expand-banner">
              Modules expanded: data from source to destination, read-only. Press E to edit.
            </div>
          )}
          {expand && !expandedModel && <div className="loading">Loading…</div>}
          {expand && expandedModel && catalog ? (
            <ReactFlowProvider key={`${opened}|expanded`}>
              <Canvas
                model={expandedModel}
                catalog={catalog}
                editor={editor}
                editable={false}
                positions={expandedPositions}
                selectedId={selectedId}
                selectedEdge={selectedEdge}
                onSelect={setSelectedId}
                onSelectEdge={setSelectedEdge}
                onAddAt={() => undefined}
                dark={dark}
              />
            </ReactFlowProvider>
          ) : expand ? null : canvasModel && catalog ? (
            <ReactFlowProvider key={opened}>
              <Canvas
                model={canvasModel}
                catalog={catalog}
                editor={editor}
                editable={editable}
                selectedId={selectedId}
                selectedEdge={selectedEdge}
                onSelect={setSelectedId}
                onSelectEdge={setSelectedEdge}
                onAddAt={(c, p, ctr) => void addAt(c, p, ctr)}
                onInsert={(c, e, p) => void insertOnEdge(c, e, p)}
                dark={dark}
              />
            </ReactFlowProvider>
          ) : (
            !error && <div className="loading">{model ? 'The code has a syntax error: fix it in the code panel.' : 'Loading…'}</div>
          )}
          {model && viewModel && (
            <CodePanel
              open={codeOpen}
              model={viewModel}
              selected={selected}
              onSelect={setSelectedId}
              onClose={() => toggleCode(false)}
              onWrite={editor.writeText}
              onUndo={() => !expand && void editor.undo()}
              onRedo={() => !expand && void editor.redo()}
              readOnly={model.readOnly || expand}
              problems={expand ? [] : shownProblems}
              reveal={reveal}
              extra={
                tester
                  ? {
                      title: 'Test',
                      active: testActive,
                      onActivate: () => setTestActive(true),
                      onDeactivate: () => setTestActive(false),
                      onClose: closeTester,
                      content:
                        tester.kind === 'regex' ? (
                          <RegexTester
                            key={`${tester.at.node}|${tester.at.path.map((p) => `${p.name}[${p.index}]`).join('.')}|${tester.at.attr}`}
                            target={liveTarget(model, tester.at)}
                            label={`${tester.at.block} › ${tester.at.attr}`}
                            sample={sample}
                            onSample={setSample}
                            readOnly={model.readOnly || expand}
                            onApply={(pattern, replacement) => {
                              const at = tester.at;
                              const ops: Op[] = [{ op: 'setAttr', node: at.node, path: at.path, name: at.attr, value: pattern }];
                              if (replacement !== undefined) ops.push({ op: 'setAttr', node: at.node, path: at.path, name: 'replacement', value: replacement });
                              void editor.apply(ops);
                            }}
                            onRunPipeline={
                              model.nodes.find((n) => n.id === tester.at.node)?.component === 'loki.process' ? () => openTester({ kind: 'run', node: tester.at.node }) : undefined
                            }
                            onClose={closeTester}
                          />
                        ) : (
                          <PipelineRunner
                            key={tester.node}
                            path={opened}
                            files={viewModel.files.map((f) => f.path)}
                            node={viewModel.nodes.find((n) => n.id === tester.node && n.component === 'loki.process') ?? null}
                            sample={sample}
                            onSample={setSample}
                            labels={sampleLabels}
                            onLabels={setSampleLabels}
                            onClose={closeTester}
                            onReveal={(file, line) => {
                              const text = viewModel.files.find((f) => f.path === file)?.text ?? '';
                              let from = 0;
                              for (let i = 1; i < line && from >= 0; i++) from = text.indexOf('\n', from) + 1;
                              setTestActive(false);
                              setReveal({ file, from: Math.max(0, from), seq: Date.now() });
                            }}
                          />
                        ),
                    }
                  : undefined
              }
            />
          )}
          <div className="toasts">
            {editor.toasts.map((t) => (
              <div key={t.id} className={`toast toast-${t.kind}`}>
                {t.text}
              </div>
            ))}
          </div>
        </section>
        {selected && viewModel && catalog && <SideResizer width={inspectorW} onWidth={resizeInspector} />}
        {selected && viewModel && catalog && (
          <Inspector
            key={selected.id}
            node={selected}
            model={viewModel}
            catalog={catalog}
            editable={editable}
            editor={editor}
            onSelect={(id) => {
              setSelectedEdge(null);
              setSelectedId(id);
            }}
            onShowCode={() => toggleCode(true)}
            onOpenFile={(f) => setOpened(f)}
            onClose={() => setSelectedId(null)}
            onDelete={() => deleteNode(selected.id)}
            onTest={(t) => openTester({ kind: 'regex', at: { node: t.node, path: t.path, block: t.block, attr: t.attr } })}
            onRun={selected.component === 'loki.process' && selected.kind === 'component' ? () => openTester({ kind: 'run', node: selected.id }) : undefined}
          />
        )}
      </div>
      {confirm && <ConfirmDialog confirm={confirm} onClose={() => setConfirm(null)} />}
      {deployOpen && git && (
        <DeployDialog
          git={git}
          onClose={() => setDeployOpen(false)}
          onValidated={(v) => setCheck({ v, version: editor.version })}
          onDeployed={refreshGit}
          onReveal={(p) => {
            setDeployOpen(false);
            showProblem(p);
          }}
        />
      )}
    </div>
  );
}
