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
// For dropping a component on a connection: one logs and one metrics connection.
writeFileSync(
  join(dir, 'insert.alloy'),
  [
    'loki.source.file "app" {',
    '\ttargets    = []',
    '\tforward_to = [loki.write.out.receiver]',
    '}',
    '',
    'loki.write "out" {',
    '\tendpoint {',
    '\t\turl = "http://loki:3100/loki/api/v1/push"',
    '\t}',
    '}',
    '',
    'prometheus.scrape "s" {',
    '\ttargets    = []',
    '\tforward_to = [prometheus.remote_write.out.receiver]',
    '}',
    '',
    'prometheus.remote_write "out" {',
    '\tendpoint {',
    '\t\turl = "http://prometheus:9090/api/v1/write"',
    '\t}',
    '}',
    '',
  ].join('\n'),
);
// For deprecated function names: three in one field, one in a nested block.
writeFileSync(
  join(dir, 'deprecated.alloy'),
  [
    'local.file_match "logs" {',
    '\tpath_targets = [{"__path__" = split(sys.env("LOG_DIRS"), ",")[0], "job" = to_lower(env("JOB"))}]',
    '}',
    '',
    'loki.process "p" {',
    '\tforward_to = [loki.echo.out.receiver]',
    '',
    '\tstage.static_labels {',
    '\t\tvalues = {env = trim_space(env("ENV"))}',
    '\t}',
    '}',
    '',
    'loki.echo "out" { }',
    '',
  ].join('\n'),
);
// For hints about function calls: a call typed into a list row, as text.
// Two copies: the inspector test and the code panel test run side by side.
const hintsSrc = [
  'loki.source.kafka "k" {',
  '\tbrokers    = ["string.split(sys.env(\\"BROKERS\\"))"]',
  '\ttopics     = ["t"]',
  '\tforward_to = []',
  '}',
  '',
].join('\n');
for (const f of ['hints.alloy', 'hints-code.alloy']) writeFileSync(join(dir, f), hintsSrc);

// For the relabel rule editor: an empty rule (Alloy refuses it when it starts).
writeFileSync(join(dir, 'rules.alloy'), 'loki.relabel "r" {\n\tforward_to = []\n\n\trule { }\n}\n');

// Canvas positions are kept outside the project, in e2e/.layouts/.work.
const layouts = join(import.meta.dirname, '.layouts', '.work');
mkdirSync(layouts, { recursive: true });
for (const f of readdirSync(layouts)) {
  if (f.endsWith('.canvas.json')) unlinkSync(join(layouts, f));
}
