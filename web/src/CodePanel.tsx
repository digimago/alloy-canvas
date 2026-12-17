// The slide-in panel with the Alloy code of the opened file(s).
// Typing writes the file after a short pause; the canvas follows (or freezes
// while the text does not parse). Undo/redo go through the editor's history
// on the server, so canvas and code edits undo in one order.
import { useEffect, useRef, useState } from 'react';
import { Compartment, EditorState, RangeSetBuilder, StateEffect, StateField } from '@codemirror/state';
import { Decoration, EditorView, drawSelection, highlightActiveLine, keymap, lineNumbers, type DecorationSet } from '@codemirror/view';
import { defaultKeymap, indentWithTab } from '@codemirror/commands';
import { alloyHighlight, alloyLanguage } from './alloyLang';
import { codeHelp } from './codeHelp';
import type { Model, ModelNode, Problem } from './api';

const setSelected = StateEffect.define<{ from: number; to: number } | null>();
const selectedField = StateField.define<DecorationSet>({
  create: () => Decoration.none,
  update(deco, tr) {
    deco = deco.map(tr.changes);
    for (const e of tr.effects) {
      if (!e.is(setSelected)) continue;
      if (!e.value || e.value.from >= e.value.to) return Decoration.none;
      // Whole lines of the block, so the highlight reads as a band.
      const b = new RangeSetBuilder<Decoration>();
      const doc = tr.state.doc;
      const first = doc.lineAt(e.value.from).number;
      const last = doc.lineAt(Math.max(e.value.from, e.value.to - 1)).number;
      for (let l = first; l <= last; l++) {
        const line = doc.line(l);
        b.add(line.from, line.from, Decoration.line({ class: 'cm-node-selected' }));
      }
      deco = b.finish();
    }
    return deco;
  },
  provide: (f) => EditorView.decorations.from(f),
});

function problemMarks(problems: Problem[], length: number): DecorationSet {
  const marks = problems
    .map((p) => ({ from: Math.min(p.range.from, length), to: Math.min(Math.max(p.range.to, p.range.from + 1), length), p }))
    .filter((m) => m.to > m.from)
    .sort((a, b) => a.from - b.from);
  return Decoration.set(
    marks.map((m) =>
      Decoration.mark({ class: m.p.severity === 'error' ? 'cm-problem-error' : 'cm-problem-warning', problem: m.p }).range(m.from, m.to),
    ),
  );
}

const setProblems = StateEffect.define<DecorationSet>();
const problemField = StateField.define<DecorationSet>({
  create: () => Decoration.none,
  update(deco, tr) {
    deco = deco.map(tr.changes);
    for (const e of tr.effects) if (e.is(setProblems)) deco = e.value;
    return deco;
  },
  provide: (f) => EditorView.decorations.from(f),
});

const WRITE_DELAY = 700;

interface Props {
  open: boolean;
  model: Model;
  selected: ModelNode | null;
  onSelect: (id: string | null) => void;
  onClose: () => void;
  onWrite: (path: string, text: string) => Promise<void>;
  onUndo: () => void;
  onRedo: () => void;
  readOnly: boolean;
  /** Problems to underline: the model's plus those of the last check. */
  problems: Problem[];
  /** Jump to a position (from a problem without a node). */
  reveal: { file: string; from: number; seq: number } | null;
  /** An extra tab next to the files, such as the regex tester. */
  extra?: { title: string; content: React.ReactNode; active: boolean; onActivate: () => void; onDeactivate: () => void; onClose: () => void };
}

const WIDTH_KEY = 'alloy-canvas.codeWidth';
const MAX_KEY = 'alloy-canvas.codeMax';
const MIN_W = 320;
// Dragging this close to the far edge maximizes the panel.
const SNAP = 48;

export function CodePanel({ open, model, selected, onSelect, onClose, onWrite, onUndo, onRedo, readOnly, problems, reveal, extra }: Props) {
  const host = useRef<HTMLDivElement>(null);
  const view = useRef<EditorView | null>(null);
  const [file, setFile] = useState(model.files[0]?.path ?? '');
  const [width, setWidth] = useState(() => Number(localStorage.getItem(WIDTH_KEY)) || 520);
  const [maximized, setMaximized] = useState(() => localStorage.getItem(MAX_KEY) === '1');
  const [dragging, setDragging] = useState(false);
  const panel = useRef<HTMLElement>(null);
  const [pending, setPending] = useState(false);
  const nodesRef = useRef(model.nodes);
  nodesRef.current = model.nodes;
  const fileRef = useRef(file);
  fileRef.current = file;
  const alloyRef = useRef(model.alloy);
  alloyRef.current = model.alloy;
  // The file's text as the server has it (problems and fixes are for this text).
  const textRef = useRef('');
  textRef.current = model.files.find((f) => f.path === file)?.text ?? '';
  const timer = useRef<number | undefined>(undefined);
  const cb = useRef({ onSelect, onWrite, onUndo, onRedo });
  cb.current = { onSelect, onWrite, onUndo, onRedo };
  const editable = useRef(new Compartment());

  /** Write what is typed now; resolves once the server has it. */
  const flush = useRef(async () => {
    if (timer.current === undefined) return;
    window.clearTimeout(timer.current);
    timer.current = undefined;
    const v = view.current;
    if (v) await cb.current.onWrite(fileRef.current, v.state.doc.toString());
    setPending(false);
  });

  // Keep the tab on a file of the current model.
  useEffect(() => {
    if (!model.files.some((f) => f.path === file)) setFile(model.files[0]?.path ?? '');
  }, [model, file]);

  // Follow the selected node to its file, only when the selection changes (so
  // the user can still switch tabs while a node is selected).
  useEffect(() => {
    if (selected && selected.file !== fileRef.current) setFile(selected.file);
  }, [selected]);

  // One editor per file tab.
  useEffect(() => {
    const text = model.files.find((f) => f.path === file)?.text ?? '';
    const flushNow = () => {
      void flush.current();
      return true;
    };
    const state = EditorState.create({
      doc: text,
      extensions: [
        lineNumbers(),
        drawSelection(),
        highlightActiveLine(),
        alloyLanguage,
        alloyHighlight,
        selectedField,
        problemField,
        codeHelp({
          parent: host.current!.closest<HTMLElement>('.app') ?? document.body,
          alloy: () => alloyRef.current,
          problemsAt: (v, pos) => {
            const out: { problem: Problem; from: number; to: number }[] = [];
            v.state.field(problemField).between(pos, pos, (from, to, d) => {
              if (from <= pos && pos <= to) out.push({ problem: d.spec.problem as Problem, from, to });
            });
            return out;
          },
          inSync: (v) => timer.current === undefined && v.state.doc.toString() === textRef.current,
          save: () => {
            timer.current = window.setTimeout(() => void flush.current(), 0);
            void flush.current();
          },
        }),
        editable.current.of(EditorState.readOnly.of(readOnly)),
        EditorState.tabSize.of(4),
        keymap.of([
          { key: 'Mod-z', run: () => (void flush.current().then(() => cb.current.onUndo()), true) },
          { key: 'Mod-Shift-z', run: () => (void flush.current().then(() => cb.current.onRedo()), true) },
          { key: 'Mod-y', run: () => (void flush.current().then(() => cb.current.onRedo()), true) },
          { key: 'Mod-s', run: flushNow },
          indentWithTab,
          ...defaultKeymap,
        ]),
        EditorView.lineWrapping,
        EditorView.domEventHandlers({ blur: () => void flush.current() }),
        EditorView.updateListener.of((u) => {
          if (u.docChanged && u.transactions.some((tr) => tr.isUserEvent('input') || tr.isUserEvent('delete') || tr.isUserEvent('move'))) {
            window.clearTimeout(timer.current);
            timer.current = window.setTimeout(() => void flush.current(), WRITE_DELAY);
            setPending(true);
          }
          if (!u.selectionSet || !u.transactions.some((tr) => tr.isUserEvent('select.pointer'))) return;
          const pos = u.state.selection.main.head;
          // Innermost node whose range holds the cursor.
          const hit = nodesRef.current
            .filter((n) => n.file === fileRef.current && n.range.from <= pos && pos <= n.range.to)
            .sort((a, b) => a.range.to - a.range.from - (b.range.to - b.range.from))[0];
          cb.current.onSelect(hit?.id ?? null);
        }),
      ],
    });
    const v = new EditorView({ state, parent: host.current! });
    view.current = v;
    return () => {
      void flush.current();
      v.destroy();
    };
    // The model is read once per tab; the effect below keeps the text current.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [file]);

  useEffect(() => {
    view.current?.dispatch({ effects: editable.current.reconfigure(EditorState.readOnly.of(readOnly)) });
  }, [readOnly]);

  // New text from the server (canvas edit, undo, reload): replace the changed
  // part only, so the cursor and scroll stay put. Skipped while typing.
  useEffect(() => {
    const v = view.current;
    if (!v) return;
    const text = model.files.find((f) => f.path === file)?.text ?? '';
    const cur = v.state.doc.toString();
    if (timer.current === undefined && cur !== text) {
      let a = 0;
      while (a < cur.length && a < text.length && cur[a] === text[a]) a++;
      let b = 0;
      while (b < cur.length - a && b < text.length - a && cur[cur.length - 1 - b] === text[text.length - 1 - b]) b++;
      v.dispatch({ changes: { from: a, to: cur.length - b, insert: text.slice(a, text.length - b) } });
    }
    if (v.state.doc.toString() === text) {
      v.dispatch({ effects: setProblems.of(problemMarks(problems.filter((p) => p.file === file), text.length)) });
    }
  }, [model, file, problems]);

  // Go to a revealed position once its file is the active tab.
  const revealed = useRef(0);
  useEffect(() => {
    if (!reveal || revealed.current === reveal.seq) return;
    if (reveal.file !== file) {
      if (model.files.some((f) => f.path === reveal.file)) setFile(reveal.file);
      return;
    }
    const v = view.current;
    if (!v) return;
    revealed.current = reveal.seq;
    const pos = Math.min(reveal.from, v.state.doc.length);
    v.dispatch({ selection: { anchor: pos }, effects: EditorView.scrollIntoView(pos, { y: 'center' }) });
    v.focus();
  }, [reveal, file, model]);

  // Highlight and scroll to the selected node.
  useEffect(() => {
    const v = view.current;
    if (!v) return;
    if (!selected || selected.file !== file || v.state.doc.toString() !== model.files.find((f) => f.path === file)?.text) {
      v.dispatch({ effects: setSelected.of(null) });
      return;
    }
    const { from, to } = selected.range;
    const effects: StateEffect<unknown>[] = [setSelected.of({ from, to })];
    // Do not jump away from where the user is typing.
    if (!v.hasFocus) effects.push(EditorView.scrollIntoView(from, { y: 'start', yMargin: 48 }));
    v.dispatch({ effects });
  }, [selected, file, model, open]);

  const setMax = (m: boolean) => {
    setMaximized(m);
    localStorage.setItem(MAX_KEY, m ? '1' : '0');
  };

  const startResize = (e: React.PointerEvent) => {
    if (e.button !== 0) return;
    e.preventDefault();
    const room = panel.current?.parentElement?.getBoundingClientRect().width ?? window.innerWidth;
    const startX = e.clientX;
    const startW = maximized ? room : width;
    let w = startW;
    setDragging(true);
    document.body.classList.add('col-resizing');
    const move = (ev: PointerEvent) => {
      w = Math.max(MIN_W, Math.min(room, startW + startX - ev.clientX));
      setMaximized(false);
      setWidth(w);
    };
    const up = () => {
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', up);
      setDragging(false);
      document.body.classList.remove('col-resizing');
      if (w >= room - SNAP) {
        setMax(true);
        // Restoring goes back to the width before the drag.
        setWidth(startW >= room - SNAP ? Number(localStorage.getItem(WIDTH_KEY)) || 520 : startW);
        return;
      }
      setMax(false);
      localStorage.setItem(WIDTH_KEY, String(Math.round(w)));
    };
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', up);
  };

  return (
    <aside
      ref={panel}
      className={`code-panel ${open ? 'open' : ''} ${maximized ? 'maximized' : ''} ${dragging ? 'dragging' : ''}`}
      style={{ width: maximized ? '100%' : width }}
      aria-hidden={!open}
    >
      <div
        className="code-resize"
        onPointerDown={startResize}
        onDoubleClick={() => setMax(!maximized)}
        title="Drag to resize, double-click to maximize or restore"
      />
      <div className="code-head">
        <div className="code-tabs">
          {model.files.map((f) => (
            <button
              key={f.path}
              className={`code-tab ${f.path === file && !extra?.active ? 'active' : ''} ${f.broken ? 'broken' : ''}`}
              onClick={() => {
                setFile(f.path);
                extra?.onDeactivate();
              }}
              title={f.path}
            >
              {f.path.split('/').pop()}
            </button>
          ))}
          {extra && (
            <span className={`code-tab code-tab-extra ${extra.active ? 'active' : ''}`}>
              <button className="code-tab-name" onClick={extra.onActivate}>
                {extra.title}
              </button>
              <button className="code-tab-x" onClick={extra.onClose} title={`Close ${extra.title}`} aria-label={`Close ${extra.title}`}>
                ×
              </button>
            </span>
          )}
        </div>
        {readOnly ? (
          <span className="code-ro" title="The project is read-only">read-only</span>
        ) : (
          <span className={`code-ro ${pending ? 'pending' : ''}`} title="Changes are written to disk after a short pause (⌘S writes now)">
            {pending ? 'editing…' : model.files.find((f) => f.path === file)?.broken ? 'syntax error' : 'saved'}
          </span>
        )}
        <button
          className="icon-btn"
          onClick={() => setMax(!maximized)}
          title={maximized ? 'Restore the panel width' : 'Maximize the panel'}
          aria-label={maximized ? 'Restore' : 'Maximize'}
        >
          {maximized ? '⤡' : '⤢'}
        </button>
        <button className="icon-btn" onClick={onClose} title="Close (C)">
          ✕
        </button>
      </div>
      <div className="code-path mono" hidden={extra?.active}>
        {file}
      </div>
      <div className="code-editor" ref={host} hidden={extra?.active} />
      {extra?.active && <div className="code-extra">{extra.content}</div>}
    </aside>
  );
}
