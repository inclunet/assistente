export const DEEP_LINK_PROTOCOL = 'assistente';
export const DEEP_LINK_PREFIX = `${DEEP_LINK_PROTOCOL}://`;

export function isDeepLink(href: string): boolean {
  return href.startsWith(DEEP_LINK_PREFIX);
}

export function contentLinkKind(url: string): 'internal' | 'web' | undefined {
  if (isDeepLink(url)) return 'internal';
  if (/^https?:\/\//i.test(url)) return 'web';
}
