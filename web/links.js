// Link destination rules shared by preview, navigation and diagnostics UI.
// Match the Go vault resolver; a click is still resolved against the live
// server tree so a stale client cannot silently choose a duplicated title.
const ignored = new Set([".collector", ".not1", ".git", ".obsidian", ".trash", "node_modules", ".idea", ".vscode", "__pycache__"]);
const trimMD = (s) => s.replace(/\.md$/i, "");
const valid = (s) => s && !/[\\\0\r\n]/.test(s) && s.split("/").every(p => p && !p.startsWith(".") && !ignored.has(p));
const whitespace = (c) => c === " " || c === "\t" || c === "\r";
export const unescapeDestination = (s) => String(s).replace(/\\([\x20\t\x21-\x2f\x3a-\x40\x5b-\x60\x7b-\x7e])/g, "$1");
export const externalReference = (s) => /^(?:[a-z][a-z0-9+.-]*:|\/|#)/i.test(s);

export function decodeDestination(raw) {
  let end = raw.length;
  for (let i = 0; i < raw.length; i++) {
    if (raw[i] === "\\" && i + 1 < raw.length) { i++; continue; }
    if (raw[i] === "#" || raw[i] === "?") { end = i; break; }
  }
  const spelling = unescapeDestination(raw.slice(0, end)).replace(/%(?![0-9a-f]{2})/gi, "%25");
  try {
    const decoded = decodeURIComponent(spelling);
    return /[\\\0\r\n]/.test(decoded) ? null : decoded;
  } catch { return null; }
}

export function resolveRelative(fromPath, raw) {
  if (externalReference(unescapeDestination(raw))) return null;
  const decoded = decodeDestination(raw);
  if (!decoded || decoded.startsWith("/")) return null;
  const parts = String(fromPath || "").split("/").slice(0, -1).filter(Boolean);
  for (const p of decoded.split("/")) {
    if (!p || p === ".") continue;
    if (p === "..") {
      if (!parts.length) return null;
      parts.pop();
    } else parts.push(p);
  }
  const rel = parts.join("/");
  return valid(rel) ? rel : null;
}

function add(map, key, p) {
  if (!map.has(key)) map.set(key, []);
  map.get(key).push(p);
}
function result(pages) {
  if (!pages?.length) return { status: "missing" };
  if (pages.length === 1) return { status: "resolved", path: pages[0].path };
  return { status: "ambiguous", candidates: [...pages].sort((a,b) => a.path.localeCompare(b.path)) };
}

export class LinkResolver {
  constructor(pages = []) {
    this.titles = new Map();
    this.paths = new Map();
    this.stems = new Map();
    this.exact = new Map();
    for (const p of pages) {
      const title = p.title || trimMD(p.path.split("/").pop());
      const page = { path: p.path, title };
      this.exact.set(p.path, page);
      add(this.titles, title.toLowerCase(), page);
      add(this.stems, trimMD(p.path), page);
      add(this.paths, trimMD(p.path).toLowerCase(), page);
    }
  }
  wiki(raw) {
    let target = String(raw).trim();
    if (!target) return { status: "missing" };
    if (target.includes("/")) {
      target = target.replace(/^\.\//, "");
      if (!valid(target)) return { status: "invalid" };
      const exact = this.exact.get(target);
      if (exact) return result([exact]);
      const stem = this.stems.get(target);
      if (stem?.length) return result(stem);
      return result(this.paths.get(trimMD(target).toLowerCase()));
    }
    return result(this.titles.get(trimMD(target).toLowerCase()));
  }
  markdown(path) {
    if (!path) return { status: "invalid" };
    const p = this.exact.get(path);
    return result(p ? [p] : []);
  }
  // When a chosen title is ambiguous, write a vault-qualified wiki target.
  linkFor(path, title) {
    title ||= trimMD(path.split("/").pop());
    const res = this.wiki(title);
    if (res.status === "resolved" && res.path === path) return `[[${title}]]`;
    const qualified = path.includes("/") ? path : "./" + path;
    return `[[${qualified}|${title}]]`;
  }
}

function escapedEnd(s,i,end) {
  while (i < s.length) {
    if (s[i] === "\\" && i+1 < s.length) { i+=2; continue; }
    if (s[i] === end) return i;
    if (s[i] === "\n" || (s[i]==="[" && end==="]")) return -1;
    i++;
  }
  return -1;
}
function destination(s,open) {
  let i=open+1,start,end;
  while (whitespace(s[i])) i++;
  if (i>=s.length) return null;
  if (s[i]==="<") {
    start=i+1; end=escapedEnd(s,start,">");
    if (end<0) return null;
    i=end+1;
  } else {
    start=i; let depth=0;
    while (i<s.length) {
      const c=s[i];
      if (c==="\n") return null;
      if (c==="\\"&&i+1<s.length) {i+=2;continue;}
      if (c==="(") depth++;
      if (c===")") {if (!depth) break; depth--;}
      if (whitespace(c)) break;
      i++;
    }
    if (depth) return null;
    end=i;
  }
  if (start===end) return null;
  while (whitespace(s[i])) i++;
  if (s[i]==='"'||s[i]==="'") {
    const q=escapedEnd(s,i+1,s[i]);
    if (q<0) return null;
    i=q+1;
    while (whitespace(s[i])) i++;
  }
  return s[i]===")" ? {start,end,after:i+1} : null;
}

// Scan inline links before escaping their HTML. This preserves raw targets
// such as "A&B.md", escaped spaces and literal percent escapes.
export function inlineLinks(text) {
  const out=[];
  for (let i=0;i<text.length;) {
    if (text[i]==="\\"&&i+1<text.length) {i+=2;continue;}
    if (text[i]==="`") {
      let j=i+1;
      while (text[j]==="`") j++;
      const run=text.slice(i,j);
      for (let k=j;k<text.length;) {
        if (text[k]!=="`") {k++;continue;}
        let l=k+1;
        while (text[l]==="`") l++;
        if (text.slice(k,l)===run) {j=l;break;}
        k=l;
      }
      i=j;continue;
    }
    if (text.startsWith("[[",i)) {
      let end=i+2;
      while (end<text.length && !/[\[\]\n]/.test(text[end])) end++;
      if (text.slice(end,end+2)==="]]") {
        const inside=text.slice(i+2,end);
        const target=inside.split(/[|#]/,1)[0].trim();
        const alias=inside.includes("|")?inside.slice(inside.indexOf("|")+1):"";
        if (target) out.push({start:i,end:end+2,kind:"wiki",target,label:alias||target});
        i=end+2;continue;
      }
    }
    const image=text[i]==="!"&&text[i+1]==="[";
    if (text[i]==="["||image) {
      const label=i+(image?1:0);
      const close=escapedEnd(text,label+1,"]");
      if (close>=0&&text[close+1]==="(") {
        const dest=destination(text,close+1);
        if (dest) {
          out.push({start:i,end:dest.after,kind:image?"image":"markdown",target:text.slice(dest.start,dest.end),label:text.slice(label+1,close)});
          i=dest.after;continue;
        }
      }
    }
    i++;
  }
  return out;
}

// Encode path components exactly once, including characters encodeURI leaves
// as fragments, queries or Markdown delimiters.
export function encodeLocalPath(path) {
  return path.split("/").map(p => encodeURIComponent(p).replace(/[!'()*]/g, ch => "%"+ch.charCodeAt(0).toString(16).toUpperCase())).join("/");
}
