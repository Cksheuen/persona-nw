import { linkRoute } from "../../lib/links";
import { splitCode, trimURL } from "../../ui/Markdown";

// The same bare-URL boundary as the chat Markdown's linkify: a link ends at whitespace or any non-ASCII character.
const BARE = /(^|[^\x21-\x7e]|[\s(])(https?:\/\/[\x21-\x7e]+)/g;
const LAST_SEGMENT = 24;

/** A long web address as a short label: its host and last path segment ("example.com/…/report"). */
export function shortLinkLabel(url: string): string {
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch {
    return url;
  }
  const host = parsed.hostname.replace(/^www\./, "");
  const parts = parsed.pathname.split("/").filter(Boolean);
  let last = parts.at(-1) ?? "";
  try {
    last = decodeURIComponent(last);
  } catch {
    // keep the escaped form
  }
  if (last.length > LAST_SEGMENT) last = last.slice(0, LAST_SEGMENT - 1) + "…";
  if (!last) return host;
  return parts.length === 1 && !parsed.search ? `${host}/${last}` : `${host}/…/${last}`;
}

/** Writes bare web addresses outside code as Markdown links with short labels. Links to a Persona page stay bare:
 *  the chat Markdown already names them (a task by its title, a conversation by its name). */
export function shortenBareLinks(md: string): string {
  return splitCode(md)
    .map((part, i) => i % 2 ? part : part.replace(BARE, (match, pre: string, url: string, offset: number, all: string) => {
      if (pre === "(" && all.slice(Math.max(0, offset - 1), offset + 1) === "](") return match;
      const href = trimURL(url);
      if (/[<>]/.test(href) || linkRoute(href).kind !== "web") return match;
      const label = shortLinkLabel(href).replace(/[[\]\\]/g, "\\$&");
      return `${pre}[${label}](<${href}>)${url.slice(href.length)}`;
    }))
    .join("");
}
