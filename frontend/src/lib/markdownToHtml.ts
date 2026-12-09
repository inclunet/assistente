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
export function markdownBlockBoundaries(text: string) {
  const blocks: { start: number; end: number }[] = [];
  let through = 0;
  function advance() {
    const base = through;
    const window = text.slice(base, base + 16384);
    if (!window) return;
    const offsets = [0];
    const tokens: ReturnType<typeof md.parse> = [];
    for (const match of window.matchAll(/\r\n|[\n\r]/g)) offsets.push(match.index + match[0].length);
    md.block.parse(window.replace(/\r\n?/g, '\n'), md, {}, tokens);
    const parsed = tokens.flatMap(token => token.level === 0 && token.map
      ? [{ start: base + offsets[token.map[0]], end: base + (offsets[token.map[1]] ?? window.length) }]
      : []);
    through = base + window.length;
    if (through < text.length) {
      // O último bloco pode continuar após a janela. Retomar da sua origem.
      const tail = parsed.pop();
      through = tail?.start ?? base + offsets[offsets.length - 1];
      if (through === base) {
        // Um bloco maior que a janela não tem fim comprovado. Preservar a
        // partir dele como texto em vez de reanalisar um prefixo crescente.
        parsed.push({ start: base, end: text.length });
        through = text.length;
      }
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
  return { advance, crossing, covers: (end: number) => through >= Math.min(end, text.length) };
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
