import MarkdownIt from 'markdown-it';

const md = new MarkdownIt({
  html: false,
  xhtmlOut: false,
  breaks: false,
  linkify: true,
  typographer: true,
});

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
