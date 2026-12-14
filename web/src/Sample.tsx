// The sample log lines shared by the regex tester and the pipeline run. It is
// kept in memory in this browser tab only; nothing is written to the project.
import { useRef, useState } from 'react';
import { MAX_LINES, MAX_SAMPLE_BYTES } from './regex';

export function sampleLines(sample: string): string[] {
  const lines = sample.split(/\r?\n/);
  if (lines.length && lines[lines.length - 1] === '') lines.pop();
  return lines;
}

export function SampleEditor({ sample, onSample, notes }: { sample: string; onSample: (text: string) => void; notes?: React.ReactNode }) {
  const [note, setNote] = useState<string | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const count = sampleLines(sample).length;

  const load = async (file: File) => {
    const cut = file.size > MAX_SAMPLE_BYTES;
    let all = sampleLines(await file.slice(0, MAX_SAMPLE_BYTES).text());
    if (cut) all = all.slice(0, -1); // the last line may be cut in half
    const many = all.length > MAX_LINES;
    if (many) all = all.slice(0, MAX_LINES);
    onSample(all.join('\n'));
    setNote(cut || many ? `Loaded the first ${all.length} lines of ${file.name}.` : `Loaded ${file.name}: ${all.length} lines.`);
  };

  return (
    <>
      <div className="rx-sample-head">
        <span className="rx-label">Sample</span>
        <span className="muted">
          {count} line{count === 1 ? '' : 's'}
        </span>
        <span className="rx-spacer" />
        <button className="btn" onClick={() => fileInput.current?.click()} title="Load log lines from a file on this computer">
          Load file…
        </button>
        <button className="btn" disabled={!sample} onClick={() => onSample('')}>
          Clear
        </button>
        <input
          ref={fileInput}
          type="file"
          hidden
          onChange={(e) => {
            const f = e.target.files?.[0];
            if (f) void load(f);
            e.target.value = '';
          }}
        />
      </div>
      {notes}
      {note && <p className="rx-note">{note}</p>}
      <textarea
        className="rx-input rx-sample mono"
        value={sample}
        spellCheck={false}
        placeholder="Paste log lines here, or load a file. The sample stays in this browser tab."
        rows={6}
        onChange={(e) => {
          setNote(null);
          onSample(e.target.value);
        }}
      />
    </>
  );
}
