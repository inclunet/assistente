// A seleção do textarea usa offsets de texto. Um parágrafo também pode ocupar
// várias linhas visuais. Meça a primeira linha sem mover a seleção nem o foco.
export function caretOnFirstVisualLine(input: HTMLTextAreaElement): boolean {
  const offset = input.selectionStart;
  if (offset !== input.selectionEnd) return false;
  if (offset === 0) return true;
  const newline = input.value.indexOf('\n');
  if (newline !== -1 && offset > newline) return false;

  const style = getComputedStyle(input);
  const width = input.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight);
  if (!(width > 0)) return false;
  const mirror = document.createElement('div');
  mirror.setAttribute('aria-hidden', 'true');
  Object.assign(mirror.style, {
    position: 'fixed', visibility: 'hidden', pointerEvents: 'none', top: '0', left: '0',
    boxSizing: 'content-box', width: `${width}px`, font: style.font, lineHeight: style.lineHeight,
    letterSpacing: style.letterSpacing, wordSpacing: style.wordSpacing, tabSize: style.tabSize,
    whiteSpace: style.whiteSpace, overflowWrap: style.overflowWrap, wordBreak: style.wordBreak,
    direction: style.direction,
  });
  const text = document.createTextNode(newline < 0 ? input.value : input.value.slice(0, newline));
  mirror.append(text);
  document.body.append(mirror);
  try {
    const range = document.createRange();
    const centerAt = (index: number) => {
      range.setStart(text, index);
      range.setEnd(text, index + 1);
      const rect = range.getBoundingClientRect();
      return rect.top + rect.height / 2;
    };
    const first = centerAt(0);
    const onFirst = (index: number) => Math.abs(centerAt(index) - first) < parseFloat(style.lineHeight) / 2;
    if (!onFirst(offset - 1)) return false;
    if (offset === text.length || onFirst(offset)) return true;

    // End na primeira linha visual e Home na segunda compartilham um offset.
    // Consulte a afinidade nativa só nessa fronteira, preservando a coluna
    // preferida do navegador nas demais linhas.
    const selection = input.ownerDocument.getSelection();
    if (!selection?.modify) return false;
    selection.modify('extend', 'backward', 'lineboundary');
    if (input.selectionStart === offset) return false;
    const startsOnFirst = input.selectionStart === 0;
    input.setSelectionRange(offset, offset);
    return startsOnFirst;
  } finally {
    mirror.remove();
  }
}
