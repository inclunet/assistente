import MarkdownIt from 'markdown-it';

const md = new MarkdownIt({
  html: false,
  xhtmlOut: false,
  breaks: false,
  linkify: true,
  typographer: true,
});

// A live region e o nome da linha usam apenas uma prévia do texto público.
const REASONING_PREVIEW_LENGTH = 1200;
// Uma pequena margem permite interpretar o fechamento da marcação antes de
// cortar o texto falado. O tamanho da cadeia completa não afeta o custo.
export const REASONING_PREVIEW_SOURCE_LENGTH = REASONING_PREVIEW_LENGTH + 128;
// O chamador também pode fornecer uma prévia já limitada na origem.
function previewPrefix(text: string, limit: number): string {
  const prefix = text.slice(0, limit);
  const last = prefix.charCodeAt(prefix.length - 1);
  return last >= 0xd800 && last <= 0xdbff ? prefix.slice(0, -1) : prefix;
}

export function reasoningSpeechPreview(markdown: string, codeLabel: string): string {
  const words: string[] = [];
  function collect(tokens: ReturnType<typeof md.parse>) {
    for (const token of tokens) {
      if (token.children) collect(token.children);
      else if (token.type === 'text' || token.type === 'code_inline') words.push(token.content);
      else if (token.type === 'code_block' || token.type === 'fence') words.push(codeLabel);
      if (token.block && token.nesting !== 1 || token.type === 'softbreak' || token.type === 'hardbreak') words.push(' ');
    }
  }
  collect(md.parse(previewPrefix(markdown, REASONING_PREVIEW_SOURCE_LENGTH), {}));
  return previewPrefix(words.join('').replace(/\s+/g, ' ').trim(), REASONING_PREVIEW_LENGTH);
}

// O parser de blocos identifica inclusive listas e citações aninhadas.
// Não renderiza HTML nem analisa os elementos inline do documento inteiro.
export type MarkdownReferences = Record<string, { href: string; title: string }>;
export function markdownBlockBoundaries(text: string) {
  const references: MarkdownReferences = Object.create(null);
  const blocks: { start: number; end: number }[] = [];
  let through = 0;
  function advance() {
    const base = through;
    const window = text.slice(base, base + 16384);
    if (!window) return;
    const offsets = [0];
    const tokens: ReturnType<typeof md.parse> = [];
    for (const match of window.matchAll(/\r\n|[\n\r]/g)) offsets.push(match.index + match[0].length);
    const env: { references?: MarkdownReferences } = {};
    md.block.parse(window.replace(/\r\n?/g, '\n'), md, env, tokens);
    const parsed = tokens.flatMap(token => token.level === 0 && token.map
      ? [{ closedFence: token.type === 'fence' &&
          // O mapa inclui as duas linhas delimitadoras. O conteúdo inclui só as internas.
          token.map[1] - token.map[0] === 2 + (token.content.match(/\n/g)?.length ?? 0) +
            (token.content && !token.content.endsWith('\n') ? 1 : 0),
        start: base + offsets[token.map[0]], end: base + (offsets[token.map[1]] ?? window.length) }]
      : []);
    through = base + window.length;
    let verified = window.length;
    if (through < text.length) {
      // O último bloco pode continuar após a janela. Retomar da sua origem.
      const tail = parsed[parsed.length - 1];
      const completeLine = /[\r\n]/.test(text[through - 1]) || /[\r\n]/.test(text[through]);
      if (tail?.closedFence && (tail.end < through || completeLine)) {
        through = tail.end;
      } else {
        parsed.pop();
        through = tail?.start ?? base + offsets[offsets.length - 1];
      }
      verified = through - base;
      if (through === base) {
        // Um bloco maior que a janela não tem fim comprovado. Preservar a
        // partir dele como texto em vez de reanalisar um prefixo crescente.
        parsed.push({ closedFence: false, start: base, end: text.length });
        through = text.length;
      }
    }
    if (env.references && verified > 0) {
      // Publicar só definições do prefixo confirmado. A primeira definição
      // no documento prevalece, inclusive em uma página que tente redefini-la.
      if (verified < window.length) {
        delete env.references;
        md.block.parse(window.slice(0, verified).replace(/\r\n?/g, '\n'), md, env, []);
      }
      for (const [key, value] of Object.entries(env.references ?? {})) references[key] ??= value;
    }
    blocks.push(...parsed);
  }
  advance();
  function crossing(offset: number) {
    let low = 0, high = blocks.length;
    while (low < high) {
      const mid = (low + high) >>> 1;
      if (blocks[mid].start < offset) low = mid + 1;
      else high = mid;
    }
    const block = blocks[low - 1];
    return block && offset < block.end ? block : undefined;
  }
  return { advance, crossing, references, covers: (end: number) => through >= Math.min(end, text.length) };
}

export function markdownToHtml(markdown: string): string {
  if (!markdown) return '';
  return md.render(markdown);
}


// Catalog descriptions are third-party content. Keep document semantics and
// link labels without introducing navigation, network requests or extra Tab stops.
const reading = new MarkdownIt({ ...md.options, html: false });
reading.renderer.rules.link_open = () => '';
reading.renderer.rules.link_close = () => '';
reading.renderer.rules.image = (tokens, index, options, env, renderer) =>
  reading.utils.escapeHtml(renderer.renderInlineAsText(tokens[index].children ?? [], options, env));

export function readingMarkdownToHtml(markdown: string): string {
  return reading.render(markdown);
}
