// Minimal syntax highlighting for the Alloy configuration language.
import { HighlightStyle, StreamLanguage, syntaxHighlighting } from '@codemirror/language';
import { tags as t } from '@lezer/highlight';

interface State {
  inBlockComment: boolean;
}

export const alloyLanguage = StreamLanguage.define<State>({
  name: 'alloy',
  startState: () => ({ inBlockComment: false }),
  token(stream, state) {
    if (state.inBlockComment) {
      if (stream.skipTo('*/')) {
        stream.next();
        stream.next();
        state.inBlockComment = false;
      } else stream.skipToEnd();
      return 'comment';
    }
    if (stream.eatSpace()) return null;
    if (stream.match('//')) {
      stream.skipToEnd();
      return 'comment';
    }
    if (stream.match('/*')) {
      state.inBlockComment = true;
      return 'comment';
    }
    if (stream.match(/^"(?:[^"\\]|\\.)*"?/)) return 'string';
    if (stream.match(/^`[^`]*`?/)) return 'string';
    if (stream.match(/^-?\d+(\.\d+)?([eE][+-]?\d+)?/)) return 'number';
    if (stream.match(/^(true|false|null)\b/)) return 'atom';
    // Block header: name [ "label" ] {
    if (stream.sol() || /^\s*$/.test(stream.string.slice(0, stream.start))) {
      if (stream.match(/^[A-Za-z_][\w.]*(?=\s*("[^"]*"\s*)?\{)/)) return 'keyword';
      if (stream.match(/^[A-Za-z_]\w*(?=\s*=)/)) return 'propertyName';
    }
    if (stream.match(/^[A-Za-z_][\w]*(?=\()/)) return 'variableName.function';
    if (stream.match(/^[A-Za-z_][\w]*/)) return 'variableName';
    stream.next();
    return null;
  },
  languageData: { commentTokens: { line: '//', block: { open: '/*', close: '*/' } } },
});

const style = HighlightStyle.define([
  { tag: t.comment, color: 'var(--code-comment)', fontStyle: 'italic' },
  { tag: t.string, color: 'var(--code-string)' },
  { tag: t.number, color: 'var(--code-number)' },
  { tag: t.atom, color: 'var(--code-number)' },
  { tag: t.keyword, color: 'var(--code-block)', fontWeight: '600' },
  { tag: t.propertyName, color: 'var(--code-attr)' },
  { tag: t.function(t.variableName), color: 'var(--code-func)' },
  { tag: t.variableName, color: 'var(--code-ref)' },
]);

export const alloyHighlight = syntaxHighlighting(style);
