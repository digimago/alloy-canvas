// Editor state: the model of the opened path, edits, undo/redo and layout.
import { useCallback, useEffect, useRef, useState } from 'react';
import {
  ApiError,
  applyOps,
  fetchModel,
  hashText,
  saveLayout,
  writeFiles,
  type Change,
  type Model,
  type Op,
  type Pos,
} from './api';

export interface Toast {
  id: number;
  kind: 'error' | 'info';
  text: string;
}

export interface Editor {
  /** Load the opened path again from disk (after a deploy, or on demand). */
  reload: () => Promise<void>;
  /** Reload and forget undo/redo (after files were renamed or deleted). */
  reset: () => Promise<void>;
  model: Model | null;
  /** The model the canvas shows: the last one without syntax errors. */
  canvasModel: Model | null;
  /** True while the code has syntax errors: the canvas is frozen. */
  frozen: boolean;
  error: string | null;
  toasts: Toast[];
  /** Goes up with every change written to disk (for git status and stale checks). */
  version: number;
  canUndo: boolean;
  canRedo: boolean;
  apply: (ops: Op[]) => Promise<Model | null>;
  writeText: (path: string, text: string) => Promise<void>;
  undo: () => Promise<void>;
  redo: () => Promise<void>;
  /** Positions relative to the parent, this session (and saved to the sidecar). */
  positions: React.RefObject<Map<string, Pos>>;
  savePositions: (moved: { id: string; file: string; pos: Pos }[]) => void;
  /** Rename a node's saved position after a rename. */
  movePosition: (from: string, to: string, file: string) => void;
  notify: (text: string, kind?: Toast['kind']) => void;
}

const hasBroken = (m: Model) => m.files.some((f) => f.broken);

export function useEditor(opened: string): Editor {
  const [model, setModelState] = useState<Model | null>(null);
  const [canvasModel, setCanvasModel] = useState<Model | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [toasts, setToasts] = useState<Toast[]>([]);
  const undoStack = useRef<Change[][]>([]);
  const redoStack = useRef<Change[][]>([]);
  const [, setStackVersion] = useState(0);
  const [version, setVersion] = useState(0);
  const positions = useRef(new Map<string, Pos>());
  const modelRef = useRef<Model | null>(null);
  const queue = useRef<Promise<unknown>>(Promise.resolve()); // one write at a time

  const notify = useCallback((text: string, kind: Toast['kind'] = 'error') => {
    const id = Date.now() + Math.random();
    setToasts((t) => [...t, { id, kind, text }]);
    setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), kind === 'error' ? 6000 : 3000);
  }, []);

  const setModel = useCallback((m: Model) => {
    modelRef.current = m;
    setModelState(m);
    // Saved positions fill in what this session has not placed yet.
    for (const l of Object.values(m.layouts)) {
      for (const [id, p] of Object.entries(l.nodes)) if (!positions.current.has(id)) positions.current.set(id, p);
    }
    if (!hasBroken(m)) setCanvasModel(m);
  }, []);

  const reload = useCallback(async () => {
    try {
      setModel(await fetchModel(opened));
      setError(null);
    } catch (e) {
      setError((e as Error).message);
    }
  }, [opened, setModel]);

  useEffect(() => {
    positions.current = new Map();
    undoStack.current = [];
    redoStack.current = [];
    setCanvasModel(null);
    setModelState(null);
    if (opened) void reload();
  }, [opened, reload]);

  const bumpStacks = () => setStackVersion((v) => v + 1);

  const handleError = useCallback(
    (e: unknown) => {
      if (e instanceof ApiError && e.status === 409) {
        notify('The files changed on disk. Reloaded the current version; please redo your last change.');
        void reload();
      } else {
        notify((e as Error).message);
      }
    },
    [notify, reload],
  );

  const enqueue = <T,>(f: () => Promise<T>): Promise<T> => {
    const p = queue.current.then(f, f);
    queue.current = p.catch(() => undefined);
    return p;
  };

  const record = (changes: Change[]) => {
    if (changes.length === 0) return;
    undoStack.current.push(changes);
    if (undoStack.current.length > 200) undoStack.current.shift();
    redoStack.current = [];
    bumpStacks();
  };

  const apply = useCallback(
    (ops: Op[]) =>
      enqueue(async () => {
        const m = modelRef.current;
        if (!m) return null;
        try {
          const base = Object.fromEntries(m.files.map((f) => [f.path, f.hash]));
          const res = await applyOps(opened, ops, base);
          record(res.changes);
          setModel(res.model);
          setVersion((v) => v + 1);
          return res.model;
        } catch (e) {
          handleError(e);
          return null;
        }
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [opened, setModel, handleError],
  );

  const writeText = useCallback(
    (path: string, text: string) =>
      enqueue(async () => {
        const m = modelRef.current;
        const f = m?.files.find((x) => x.path === path);
        if (!m || !f || f.text === text) return;
        try {
          const res = await writeFiles(opened, [{ path, text, base: f.hash }]);
          record(res.changes);
          setModel(res.model);
          setVersion((v) => v + 1);
        } catch (e) {
          handleError(e);
        }
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [opened, setModel, handleError],
  );

  const replay = useCallback(
    (from: React.RefObject<Change[][]>, to: React.RefObject<Change[][]>, side: 'before' | 'after') =>
      enqueue(async () => {
        const changes = from.current.pop();
        bumpStacks();
        if (!changes) return;
        try {
          const other = side === 'before' ? 'after' : 'before';
          const files = await Promise.all(
            changes.map(async (c) => ({ path: c.path, text: c[side], base: await hashText(c[other]) })),
          );
          const res = await writeFiles(opened, files);
          to.current.push(changes);
          bumpStacks();
          setModel(res.model);
          setVersion((v) => v + 1);
        } catch (e) {
          handleError(e);
        }
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [opened, setModel, handleError],
  );

  const undo = useCallback(() => replay(undoStack, redoStack, 'before'), [replay]);
  const redo = useCallback(() => replay(redoStack, undoStack, 'after'), [replay]);

  /** Write a file's sidecar: its saved positions, minus nodes that no longer exist. */
  const persistLayout = useCallback(
    (files: Set<string>) => {
      const m = modelRef.current;
      if (!m || m.readOnly) return;
      for (const file of files) {
        const exists = new Set(m.nodes.filter((n) => n.file === file).map((n) => n.id));
        const nodes = Object.fromEntries(Object.entries(m.layouts[file]?.nodes ?? {}).filter(([id]) => exists.has(id)));
        void saveLayout(file, { nodes }).catch((e) => notify(`Could not save the layout: ${(e as Error).message}`));
      }
    },
    [notify],
  );

  const savePositions = useCallback(
    (moved: { id: string; file: string; pos: Pos }[]) => {
      const m = modelRef.current;
      if (!m) return;
      const files = new Set<string>();
      for (const { id, file, pos } of moved) {
        positions.current.set(id, pos);
        m.layouts[file] ??= { nodes: {} };
        m.layouts[file].nodes[id] = pos;
        files.add(file);
      }
      persistLayout(files);
    },
    [persistLayout],
  );

  const movePosition = useCallback(
    (from: string, to: string, file: string) => {
      const p = positions.current.get(from);
      if (p) positions.current.set(to, p);
      const m = modelRef.current;
      const saved = m?.layouts[file]?.nodes;
      if (saved && saved[from]) {
        saved[to] = saved[from];
        delete saved[from];
        persistLayout(new Set([file]));
      }
    },
    [persistLayout],
  );

  const reset = useCallback(async () => {
    undoStack.current = [];
    redoStack.current = [];
    await reload();
  }, [reload]);

  return {
    reload,
    reset,
    model,
    canvasModel,
    frozen: !!model && hasBroken(model),
    error,
    toasts,
    version,
    canUndo: undoStack.current.length > 0,
    canRedo: redoStack.current.length > 0,
    apply,
    writeText,
    undo,
    redo,
    positions,
    savePositions,
    movePosition,
    notify,
  };
}
