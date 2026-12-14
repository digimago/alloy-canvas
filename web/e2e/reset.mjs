// Gives the e2e server a fresh project: e2e/.work with an empty file and one to test a regex in.
import { mkdirSync, readdirSync, unlinkSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

const dir = join(import.meta.dirname, '.work');
mkdirSync(dir, { recursive: true });
for (const f of readdirSync(dir)) {
  if (f.endsWith('.alloy') || f.endsWith('.canvas.json')) unlinkSync(join(dir, f));
}
writeFileSync(join(dir, 'pipeline.alloy'), '');
// For the pipeline run test.
writeFileSync(
  join(dir, 'run.alloy'),
  [
    'loki.process "fw" {',
    '\tforward_to = [loki.process.tag.receiver]',
    '',
    '\tstage.regex {',
    '\t\texpression = `src=(?P<src>\\S+) act=(?P<act>\\S+)`',
    '\t}',
    '',
    '\tstage.labels {',
    '\t\tvalues = {act = ""}',
    '\t}',
    '',
    '\tstage.drop {',
    '\t\tsource     = "act"',
    '\t\texpression = "allow"',
    '\t}',
    '}',
    '',
    'loki.process "tag" {',
    '\tforward_to = []',
    '',
    '\tstage.static_labels {',
    '\t\tvalues = {checked = "yes"}',
    '\t}',
    '}',
    '',
  ].join('\n'),
);
// For the regex tester test.
writeFileSync(
  join(dir, 'regex.alloy'),
  'loki.process "fw" {\n\tforward_to = []\n\n\tstage.regex {\n\t\texpression = `src=(?P<src>\\S+)`\n\t}\n}\n',
);
// For the map/list rows and regex field test.
writeFileSync(
  join(dir, 'rows.alloy'),
  [
    'loki.process "p" {',
    '\tforward_to = []',
    '',
    '\tstage.json {',
    '\t\texpressions = {trace_id = ""}',
    '\t}',
    '',
    '\tstage.regex {',
    '\t\texpression = `^(?P<ip>\\S+)`',
    '\t}',
    '}',
    '',
  ].join('\n'),
);

// Canvas positions are kept outside the project, in e2e/.layouts/.work.
const layouts = join(import.meta.dirname, '.layouts', '.work');
mkdirSync(layouts, { recursive: true });
for (const f of readdirSync(layouts)) {
  if (f.endsWith('.canvas.json')) unlinkSync(join(layouts, f));
}
