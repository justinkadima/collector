import { api, ApiError, TOKEN, CLIENT, fileUrl, setApiWorkspace, requestHeaders } from "./api.js";
import { icon } from "./icons.js";
import { renderMarkdown, renderInline, toggleTask, escapeHtml } from "./markdown.js";
import {
  initCells,
  finishActiveCell,
  startCellEdit,
  openCellMenu,
  showRowGrip,
  hideRowGrip,
  showColGrip,
  hideColGrip,
  scheduleGripHide,
} from "./cells.js";
import { fetchDatabase, renderDatabase } from "./db.js";
import { initBlocks } from "./blocks.js";
import { initEvents, askEvent, insertBlock, editTitle } from "./events.js";
import { initCalendar, toggleCalendar, refreshCalendar } from "./calendar.js";
import { autoResize, caretCoords } from "./editor.js";
import { BodyHistory, typingGroup } from "./history.js";
import { LinkResolver, resolveRelative, encodeLocalPath } from "./links.js";

const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => [...root.querySelectorAll(sel)];

const state = {
  workspace: "",
  needsWorkspace: true,
  tree: null,
  icons: {},
  theme: "light",
  page: null,
  // The editable fields last acknowledged by the disk. A write in flight
  // must never acknowledge a newer edit or a different page's editor.
  savedFields: null,
  dirty: false,
  conflict: false,
  saving: false,
  savePromise: null,
  viewPromise: null,
  relocationPromise: null,
  pendingLinkPlans: new Map(),
  saveTimer: 0,
  editRevision: 0,
  pageEpoch: 0,
  workspaceSwitching: false,
  workspaceStale: false,
  externalPending: false,
  externalRevision: 0,
  backlinks: [],
  expanded: new Set(),
  recentPages: [],
  recentWorkspaces: [],
  sidebarWidth: 264,
  linkResolver: new LinkResolver(),
  pageCount: 0,
  openSeq: 0,
  db: null,
  dbView: null,
};

const el = {};
let blocks = null;

/** Where the caret is on screen, for anchoring popups. */
function caretBox() {
  return blocks?.caretBox() || caretCoords(el.editor, el.editor.selectionStart);
}
const pageHistory = new BodyHistory();
let overlay = null;
let menu = null;
let slash = { open: false, start: 0, query: "", items: [], sel: 0, node: null };
let linker = { open: false, start: 0, query: "", items: [], sel: 0, node: null };

/* ------------------------------------------------------------------ utils */

function toast(message, kind = "") {
  const node = document.createElement("div");
  node.className = "toast" + (kind ? " " + kind : "");
  node.textContent = message;
  $("#toasts").appendChild(node);
  setTimeout(() => {
    node.style.transition = "opacity .2s";
    node.style.opacity = "0";
    setTimeout(() => node.remove(), 250);
  }, kind === "error" ? 5200 : 2400);
}

function debounce(fn, ms) {
  let t;
  return (...args) => {
    clearTimeout(t);
    t = setTimeout(() => fn(...args), ms);
  };
}

const dateFmt = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric", year: "numeric" });
function fmtDate(ns) {
  if (!ns) return "";
  const d = new Date(ns / 1e6);
  if (Number.isNaN(d.getTime()) || d.getFullYear() < 1970) return "";
  return dateFmt.format(d);
}
function fmtTime(ns) {
  if (!ns) return "";
  const d = new Date(ns / 1e6);
  const diff = (Date.now() - d.getTime()) / 1000;
  if (diff < 60) return "just now";
  if (diff < 3600) return `${Math.floor(diff / 60)}m ago`;
  if (diff < 86400) return `${Math.floor(diff / 3600)}h ago`;
  if (diff < 86400 * 7) return `${Math.floor(diff / 86400)}d ago`;
  return fmtDate(ns);
}

function dirOf(p) {
  const i = (p || "").lastIndexOf("/");
  return i < 0 ? "" : p.slice(0, i);
}
function baseName(p) {
  const s = (p || "").split("/").pop() || "";
  return s.replace(/\.md$/i, "");
}
function titleOf(p) {
  return baseName(p);
}
function joinPath(dir, rel) {
  if (!dir) return rel;
  return dir + "/" + rel;
}
function mdCtx() {
  const source = state.page?.path || "";
  return {
    wikiStatus: (t) => state.linkResolver.wiki(t).status,
    relativeStatus: (raw) => state.linkResolver.markdown(resolveRelative(source, raw)).status,
    fileUrl: (raw) => {
      const rel = resolveRelative(source, raw);
      return rel ? fileUrl(rel) : "";
    },
  };
}

/* --------------------------------------------------------------- boot/app */

// Matches vault.DatabaseIcon: the marker the server uses for a database with no
// icon of its own. It renders as a stroke glyph so it sits next to the file
// icons instead of looking like a gray blob.
const DB_ICON = "▦";

/** HTML for a page icon: user emoji, else the database glyph, else a file. */
function pageGlyph(ic) {
  if (!ic) return icon("file");
  if (ic === DB_ICON) return icon("database");
  return escapeHtml(ic);
}

async function init() {
  cacheEls();
  applyTheme(localStorage.getItem("collector-theme") || localStorage.getItem("not1-theme") || "light");
  bindChrome();
  bindEditor();
  bindShortcuts();
  initCalendar({
    // An event is a line in a file: opening one puts you on that line.
    open: (path, line) => openPage(path, { line }),
    add: (date) => addEventDialog(date),
  });
  try {
    const data = await api("/api/bootstrap");
    onWorkspaceData(data);
  } catch (err) {
    toast(err.message, "error");
  }
  connectEvents();
}

function cacheEls() {
  el.editor = $("#editor");
  el.title = $("#page-title");
  el.page = $("#page");
  el.preview = $("#preview");
  el.scroller = $("#scroller");
  el.banner = $("#banner");
  el.backlinks = $("#backlinks");
  el.tree = $("#tree");
  el.sideRecent = $("#side-recent");
  el.crumbs = $("#crumbs");
  el.saveState = $("#save-state");
  el.pageIcon = $("#page-icon");
  el.meta = $("#page-meta");
  el.pageMenu = $("#page-menu");
  el.db = $("#db-view");
}

function applyTheme(theme) {
  state.theme = theme === "dark" ? "dark" : "light";
  document.documentElement.dataset.theme = state.theme;
  localStorage.setItem("collector-theme", state.theme);
  const btn = $("#theme-btn");
  if (btn) {
    btn.innerHTML = icon(state.theme === "dark" ? "sun" : "moon");
    btn.title = state.theme === "dark" ? "Switch to light mode" : "Switch to dark mode";
  }
}

function toggleTheme() {
  applyTheme(state.theme === "dark" ? "light" : "dark");
  api("/api/config", { method: "POST", body: { theme: state.theme } }).catch(() => {});
}

function onWorkspaceData(data) {
  if (state.workspace !== (data.workspace || "")) state.pendingLinkPlans.clear();
  state.needsWorkspace = !!data.needsWorkspace;
  state.workspace = data.workspace || "";
  setApiWorkspace(state.workspace);
  state.workspaceStale = false;
  renderLinkPlanButton();
  state.tree = data.tree || null;
  state.icons = data.icons || {};
  state.theme = data.theme || state.theme;
  state.recentPages = data.recentPages || [];
  state.recentWorkspaces = data.recentWorkspaces || [];
  state.pageCount = data.pageCount || 0;
  if (data.sidebarWidth) setSidebarWidth(data.sidebarWidth, false);
  applyTheme(state.theme);
  $("#ws-name").textContent = state.workspace ? baseName(state.workspace) : "Collector";
  $("#ws-avatar").textContent = state.workspace ? baseName(state.workspace).slice(0, 1).toUpperCase() : "n";
  $("#page-count").textContent = state.pageCount ? `${state.pageCount} page${state.pageCount === 1 ? "" : "s"}` : "";

  if (state.needsWorkspace) {
    state.page = null;
    showWelcome();
    return;
  }
  loadExpanded();
  refreshTree(true);
  $("#welcome").classList.add("hidden");
  renderSideRecent();
  renderCrumbs();
  const fromHash = hashPath();
  const target = fromHash || state.recentPages[0]?.path;
  if (target) openPage(target);
  else showEmpty();
}

function hashPath() {
  const h = decodeURIComponent(location.hash.replace(/^#\/?/, ""));
  return h || "";
}

/* -------------------------------------------------------------- workspace */

function setTitle(title) {
  document.title = title ? `${title} — Collector` : "Collector";
  if (typeof window.collectorSetTitle === "function") {
    try {
      Promise.resolve(window.collectorSetTitle(document.title)).catch(() => {});
    } catch (_) {}
  }
}

function setChrome({ workspace, page }) {
  document.body.classList.toggle("no-workspace", !workspace);
  document.body.classList.toggle("no-page", !page);
}

function showWelcome() {
  setTitle("");
  const w = $("#welcome");
  w.classList.remove("hidden");
  $("#page").classList.add("hidden");
  $("#empty").classList.add("hidden");
  setChrome({ workspace: false, page: false });
  const recents = state.recentWorkspaces || [];
  w.innerHTML = `
    <div class="logo">n</div>
    <h1>Your notes, as files.</h1>
    <p>Collector is a quiet home for a folder of markdown on your disk.<br/>No lock-in, no sync, no accounts.</p>
    <div class="open-row">
      <button class="btn-primary" id="open-folder">Open a folder…</button>
      <input class="path-input" id="ws-path" placeholder="or paste a path, e.g. ~/Notes" spellcheck="false" />
    </div>
    <p class="hint">Markdown stays readable in any editor. Search, links and backlinks<br/>are indexed locally in <code>.collector/</code>.</p>
    ${
      recents.length
        ? `<div class="recent"><h4>Recent folders</h4>${recents
            .map(
              (p) =>
                `<button data-open-ws="${escapeHtml(p)}">${icon("folder")}<span>${escapeHtml(
                  baseName(p)
                )}</span><span class="path">${escapeHtml(p)}</span></button>`
            )
            .join("")}</div>`
        : ""
    }`;
  w.querySelector("#open-folder").onclick = pickFolder;
  const input = w.querySelector("#ws-path");
  const submit = () => {
    const v = input.value.trim();
    if (v) openWorkspace(v);
  };
  input.onkeydown = (e) => {
    if (e.key === "Enter") submit();
  };
  input.onpaste = (e) => {
    const text = e.clipboardData?.getData("text");
    if (text) {
      e.preventDefault();
      input.value = text.trim();
      submit();
    }
  };
  $$("[data-open-ws]", w).forEach((b) => {
    b.onclick = () => openWorkspace(b.dataset.openWs);
  });
  setTimeout(() => $("#open-folder")?.focus(), 40);
}

function showEmpty() {
  $("#welcome").classList.add("hidden");
  $("#page").classList.add("hidden");
  $("#empty").classList.remove("hidden");
  setChrome({ workspace: true, page: false });
  setTitle(state.workspace ? state.workspace.split("/").filter(Boolean).pop() : "");
  const recent = state.recentPages || [];
  $("#empty").innerHTML = `
    <h2>Nothing open</h2>
    <p>Pick a page in the sidebar, or start something new.</p>
    <div class="row">
      <button class="btn-primary" id="empty-new">New page</button>
      <button class="btn-ghost" id="empty-search">Search</button>
    </div>
    ${
      recent.length
        ? `<div class="recent" style="margin-top:26px;text-align:left"><h4>Recently edited</h4>${recent
            .slice(0, 6)
            .map(
              (r) =>
                `<button data-open-page="${escapeHtml(r.path)}">${icon("file")}<span>${escapeHtml(
                  r.title
                )}</span><span class="path">${escapeHtml(r.dir || "")}</span></button>`
            )
            .join("")}</div>`
        : ""
    }`;
  $("#empty-new").onclick = () => createPage();
  $("#empty-search").onclick = () => openPalette();
  $$("[data-open-page]", $("#empty")).forEach((b) => {
    b.onclick = () => openPage(b.dataset.openPage);
  });
  renderCrumbs();
  updateSaveState("");
}

async function pickFolder() {
  try {
    const res = await api("/api/workspace/pick", { method: "POST", body: {} });
    if (res.cancelled || !res.path) return;
    await openWorkspace(res.path);
  } catch (err) {
    toast(err.message, "error");
  }
}

async function openWorkspace(path) {
  if (state.workspaceSwitching) return;
  state.workspaceSwitching = true;
  // No edit may be made against the old workspace while the server switches.
  ++state.openSeq;
  el.page.inert = true;
  try {
    if (!(await flushPendingSave())) return;
    const data = await api("/api/workspace", { method: "POST", body: { path } });
    replacePage(null);
    state.expanded = new Set();
    state.workspaceSwitching = false;
    onWorkspaceData(data);
    toast(`Opened ${baseName(data.workspace)}`);
  } catch (err) {
    toast(err.message, "error");
  } finally {
    state.workspaceSwitching = false;
    el.page.inert = false;
  }
}

/* ------------------------------------------------------------------ tree */

function loadExpanded() {
  try {
    const raw = localStorage.getItem("collector-expanded:" + state.workspace);
    state.expanded = new Set(raw ? JSON.parse(raw) : []);
  } catch {
    state.expanded = new Set();
  }
}
function saveExpanded() {
  localStorage.setItem("collector-expanded:" + state.workspace, JSON.stringify([...state.expanded]));
}

function indexTitles() {
  const pages = [];
  const walk = (nodes) => {
    for (const n of nodes || []) {
      if (n.dir) walk(n.children);
      else pages.push({path:n.path,title:n.name});
    }
  };
  walk(state.tree?.children);
  state.linkResolver = new LinkResolver(pages);
  // Update links without replacing the active block editor or its caret.
  for (const a of $$("[data-wiki], [data-md]", el.preview)) {
    const wiki = a.hasAttribute("data-wiki");
    const res = wiki ? state.linkResolver.wiki(a.dataset.wiki) :
      state.linkResolver.markdown(resolveRelative(state.page?.path || "", a.dataset.md));
    for (const status of ["ambiguous","missing","invalid"]) a.classList.toggle(status, res.status===status);
    if (wiki) a.title = res.status === "ambiguous" ? `Multiple pages named “${a.dataset.wiki}”; choose a target` :
      res.status === "resolved" ? `Open “${a.dataset.wiki}”` : `Unresolved link “${a.dataset.wiki}”`;
  }
}

async function refreshTree(rerender = false) {
  if (!state.workspace) return;
  try {
    const data = await api("/api/tree");
    state.tree = data.tree;
    if (data.icons) state.icons = data.icons;
    resetPageRefsCache();
    indexTitles();
    state.pageCount = countPages(state.tree);
    $("#page-count").textContent = state.pageCount
      ? `${state.pageCount} page${state.pageCount === 1 ? "" : "s"}`
      : "";
    if (rerender) renderTree();
    else renderTree();
    renderSideRecent();
    renderCrumbs();
  } catch (err) {
    /* transient */
  }
}

function countPages(node) {
  let n = 0;
  for (const c of node?.children || []) n += c.dir ? countPages(c) : 1;
  return n;
}

function renderTree() {
  el.tree.innerHTML = "";
  if (!state.tree?.children?.length) {
    const hint = document.createElement("div");
    hint.style.cssText = "padding:10px 8px;color:var(--text-faint);font-size:12.5px;line-height:1.5";
    hint.textContent = "No pages yet. Create one to get started.";
    el.tree.appendChild(hint);
    return;
  }
  const frag = document.createDocumentFragment();
  const walk = (nodes, depth) => {
    for (const n of nodes) {
      const row = document.createElement("div");
      row.className = "tree-row";
      row.dataset.path = n.path;
      row.dataset.dir = n.dir ? "1" : "0";
      row.style.paddingLeft = depth * 13 + 2 + "px";
      row.draggable = true;
      const open = n.dir && state.expanded.has(n.path);
      if (open) row.classList.add("open");
      if (!n.dir && state.page?.path === n.path) row.classList.add("active");
      row.innerHTML = `${
        n.dir
          ? `<button class="twisty" aria-label="Toggle folder">${icon("chevron-right")}</button>`
          : '<span style="width:18px;flex:0 0 auto"></span>'
      }<span class="row-icon">${
        n.dir ? icon(open ? "folder-open" : "folder") : pageGlyph(state.icons[n.path])
      }</span><span class="row-label"></span><button class="row-more" data-opens-menu="1" aria-label="Page options">${icon(
        "more"
      )}</button>`;
      row.querySelector(".row-label").textContent = n.name;
      frag.appendChild(row);
      if (n.dir && open) walk(n.children || [], depth + 1);
    }
  };
  walk(state.tree.children, 0);
  el.tree.appendChild(frag);
}

function renderSideRecent() {
  if (!el.sideRecent) return;
  const pages = state.recentPages || [];
  if (!pages.length || state.needsWorkspace) {
    el.sideRecent.innerHTML = "";
    return;
  }
  el.sideRecent.innerHTML =
    `<div class="side-label">Recent</div>` +
    pages
      .slice(0, 5)
      .map(
        (p) =>
          `<div class="tree-row" data-recent="${escapeHtml(p.path)}" title="${escapeHtml(p.path)}">
             <span style="width:18px;flex:0 0 auto"></span>
             <span class="row-icon">${pageGlyph(p.icon)}</span>
             <span class="row-label">${escapeHtml(p.title)}</span>
           </div>`
      )
      .join("");
  $$("[data-recent]", el.sideRecent).forEach((row) => {
    row.onclick = () => openPage(row.dataset.recent);
  });
}

function toggleFolder(path) {
  if (state.expanded.has(path)) state.expanded.delete(path);
  else state.expanded.add(path);
  saveExpanded();
  renderTree();
}

function markActiveRow() {
  $$(".tree-row[data-path]", el.tree).forEach((row) => {
    row.classList.toggle("active", !state.page ? false : row.dataset.path === state.page.path);
  });
}

/* -------------------------------------------------------------- open page */

// All page replacements (including new-page opens) start with a clean editor
// session. A delayed response from a former session cannot update this one.
function replacePage(page, backlinks = []) {
  clearTimeout(state.saveTimer);
  state.saveTimer = 0;
  ++state.pageEpoch;
  state.externalPending = false;
  state.externalRevision = 0;
  state.page = page;
  pageHistory.reset(page?.body || "");
  state.backlinks = backlinks;
  state.savedFields = page ? editableFields(page) : null;
  state.dirty = false;
  state.conflict = false;
  hideBanner();
}

async function openPage(path, { line = null } = {}) {
  if (!path || state.workspaceSwitching) return false;
  const seq = ++state.openSeq;
  const wasCurrent = state.page?.path === path;
  // "Await" means the acknowledged write AND any edits made during it.
  // A failure leaves the old editor intact, rather than opening another page.
  if (!(await flushPendingSave()) || seq !== state.openSeq) return false;
  if (wasCurrent && state.page) {
    // Clicking the current page need not reload its active editor. A title
    // save may have changed its path while navigating here.
    if (line != null) revealLine(line);
    return true;
  }
  try {
    const data = await api("/api/page?path=" + encodeURIComponent(path));
    if (seq !== state.openSeq || state.workspaceSwitching) return false;
    // Typing can continue while the GET is pending. Drain those edits too.
    if (!(await flushPendingSave()) || seq !== state.openSeq || state.workspaceSwitching) return false;
    replacePage(data.page, data.backlinks || []);
    renderPage();
    markActiveRow();
    history.replaceState(null, "", "#" + encodeURI(data.page.path));
    el.scroller.scrollTop = 0;
    if (line != null) revealLine(line);
    updateSaveState("");
    return true;
  } catch (err) {
    if (seq !== state.openSeq) return false;
    if (err instanceof ApiError && err.code === "not_found") {
      toast("That page no longer exists", "error");
      await refreshTree();
      if (!state.page) showEmpty();
    } else {
      toast(err.message, "error");
    }
    return false;
  }
}

async function reloadFromDisk({ discard = false } = {}) {
  if (!state.page || state.saving || state.viewPromise) return false;
  const epoch = state.pageEpoch;
  const revision = state.editRevision;
  const seq = state.openSeq;
  const path = state.page.path;
  const keepScroll = el.scroller.scrollTop;
  try {
    const data = await api("/api/page?path=" + encodeURIComponent(path));
    // An explicit Reload discards the edits that existed when it was clicked,
    // not new keystrokes or another page opened while the GET was in flight.
    if (epoch !== state.pageEpoch || seq !== state.openSeq ||
        revision !== state.editRevision || state.saving || state.viewPromise ||
        (!discard && (state.dirty || blocks?.isEditing?.() || $(".cell-editing")))) return false;
    replacePage(data.page, data.backlinks || []);
    renderPage();
    el.scroller.scrollTop = keepScroll;
    updateSaveState("");
    toast("Reloaded from disk");
    return true;
  } catch (err) {
    toast(err.message, "error");
    return false;
  }
}

function renderPage() {
  const p = state.page;
  if (!p) {
    showEmpty();
    return;
  }
  $("#welcome").classList.add("hidden");
  $("#empty").classList.add("hidden");
  el.page.classList.remove("hidden");
  $("#topbar").classList.remove("hidden");
  setChrome({ workspace: true, page: !!p });

  el.title.textContent = p.title || "";
  el.title.dataset.placeholder = "Untitled";
  setTitle(p.title || "Untitled");

  // A database without an icon of its own still reads as a database.
  const pageIcon = p.icon || (p.type === "database" ? DB_ICON : "");
  if (pageIcon) {
    el.pageIcon.innerHTML = pageGlyph(pageIcon);
    el.pageIcon.classList.remove("empty");
  } else {
    el.pageIcon.textContent = "＋ icon";
    el.pageIcon.classList.add("empty");
  }

  const isDb = p.type === "database";
  document.body.classList.toggle("is-db", isDb);
  if (isDb) {
    el.preview.classList.add("hidden");
    el.backlinks.classList.add("hidden");
    renderMeta();
    renderCrumbs();
    renderDbDescription();
    showDatabase();
    return;
  }
  el.db.classList.add("hidden");
  el.db.innerHTML = "";
  $("#db-desc").classList.add("hidden");
  state.db = null;
  state.dbView = null;

  el.editor.value = p.body || "";
  renderPreview();
  renderMeta();
  renderBacklinks();
  renderCrumbs();
}

// A database page shows a view over a folder instead of a text body. The
// definition (source, fields, view) is that page's frontmatter, so the view is
// saved with the file and survives a rebuild of the index.
async function showDatabase() {
  const seq = state.openSeq;
  el.db.classList.remove("hidden");
  el.db.innerHTML = '<div class="db-loading">Loading…</div>';
  try {
    const db = await fetchDatabase(state.page.path);
    if (seq !== state.openSeq || !state.page || state.page.type !== "database") return;
    state.db = db;
    state.dbView = renderDatabase(el.db, db, dbCtx());
  } catch (err) {
    el.db.innerHTML = "";
    toast(err.message, "error");
  }
}

// The page body of a database is its description: visible above the view,
// click to edit, saved through the normal page save path.
function renderDbDescription() {
  const node = $("#db-desc");
  const body = state.page?.body || "";
  node.classList.remove("editing");
  node.classList.toggle("hidden", !body.trim());
  node.innerHTML = body.trim() ? renderMarkdown(body, mdCtx()) : "";
  node.onclick = () => editDbDescription(node);
}

function editDbDescription(node) {
  if (node.classList.contains("editing")) return;
  node.classList.add("editing");
  node.onclick = null;
  const ta = document.createElement("textarea");
  ta.className = "db-desc-input";
  ta.value = state.page.body || "";
  ta.placeholder = "Add a description…";
  ta.spellcheck = true;
  node.innerHTML = "";
  node.appendChild(ta);
  autoResize(ta);
  ta.focus();
  ta.setSelectionRange(ta.value.length, ta.value.length);
  const undoGroup = Symbol();
  ta.oninput = (event) => {
    state.page.body = ta.value;
    scheduleSave(650, typingGroup(event, undoGroup));
    autoResize(ta);
  };
  ta.onblur = () => renderDbDescription();
}

function dbCtx() {
  return {
    openPage: (p) => openPage(p),
    toast,
    current: () => !!state.page && state.page.type === "database" && state.page.path === state.db?.path,
    refreshTree: () => {
      refreshTree(false);
    },
    saveView: (path, patch) => saveDatabaseView(path, patch),
    deleteRow: async (row) => {
      await deletePath(row.path, false);
      await state.db?._refresh?.();
    },
  };
}

function renderPreview() {
  const body = state.page?.body || "";
  // The page is being replaced under the overlay: drop any open block first.
  blocks?.reset();
  el.preview.classList.toggle("hidden", state.page?.type === "database");
  // An empty page still needs a block to click into.
  el.preview.innerHTML = body.trim()
    ? renderMarkdown(body, mdCtx())
    : '<p class="empty-doc" data-line="0" data-end="1" data-kind="p">Start writing…</p>';
  blocks?.repaint();
}

function renderMeta() {
  const p = state.page;
  if (!p) {
    el.meta.innerHTML = "";
    return;
  }
  const words = (p.body || "").trim() ? (p.body.trim().match(/\S+/g) || []).length : 0;
  const chips = [];
  chips.push(`<span>Edited ${fmtDate(p.updated)}</span>`);
  if (p.created && Math.abs(p.created - p.updated) > 60e9) {
    chips.push(`<span class="dot">·</span><span>Created ${fmtDate(p.created)}</span>`);
  }
  chips.push(`<span class="dot">·</span><span>${words} word${words === 1 ? "" : "s"}</span>`);
  (p.tags || []).forEach((t) => chips.push(`<span class="chip">#${escapeHtml(t)}</span>`));
  el.meta.innerHTML = chips.join(" ");
}

function renderBacklinks() {
  const refs = state.backlinks || [];
  if (!refs.length) {
    el.backlinks.classList.add("hidden");
    return;
  }
  el.backlinks.classList.remove("hidden");
  el.backlinks.innerHTML =
    `<h3>Linked references</h3>` +
    refs
      .map(
        (r) =>
          `<button class="backlink" data-path="${escapeHtml(r.path)}">${
            r.icon ? `<span>${escapeHtml(r.icon)}</span>` : icon("file")
          }<span>${escapeHtml(r.title)}</span></button>`
      )
      .join("");
  $$(".backlink", el.backlinks).forEach((b) => {
    b.onclick = () => openPage(b.dataset.path);
  });
}

function renderCrumbs() {
  if (!state.page) {
    el.crumbs.innerHTML = state.workspace
      ? `<button data-dir="">${icon("folder")}<span style="margin-left:6px">${escapeHtml(
          baseName(state.workspace)
        )}</span></button>`
      : "";
    return;
  }
  const parts = state.page.path.split("/");
  const segs = [];
  let acc = "";
  for (let i = 0; i < parts.length - 1; i++) {
    acc = acc ? acc + "/" + parts[i] : parts[i];
    segs.push({ label: parts[i], path: acc });
  }
  el.crumbs.innerHTML =
    segs
      .map(
        (s) =>
          `<button data-dir="${escapeHtml(s.path)}">${escapeHtml(s.label)}</button><span class="sep">/</span>`
      )
      .join("") +
    `<span class="crumb-current">${escapeHtml(state.page.title || "Untitled")}</span>`;
  $$("[data-dir]", el.crumbs).forEach((b) => {
    b.onclick = () => {
      const p = b.dataset.dir;
      const parts2 = p.split("/");
      let acc2 = "";
      for (const seg of parts2) {
        acc2 = acc2 ? acc2 + "/" + seg : seg;
        state.expanded.add(acc2);
      }
      saveExpanded();
      renderTree();
      const row = el.tree.querySelector(`.tree-row[data-path="${CSS.escape(p)}"]`);
      row?.scrollIntoView({ block: "nearest" });
    };
  });
}

/* ------------------------------------------------------------------- mode */

// There is no read mode and no write mode: the rendered page is the editor.
// Clicking a block puts a textarea over it (see blocks.js).

/* ------------------------------------------------------------------- save */

function updateSaveState(kind) {
  const map = { saving: "Saving…", saved: "Saved", error: "Not saved", conflict: "Conflict", workspace: "Workspace changed", checking: "Checking…" };
  el.saveState.textContent = map[kind] || "";
  el.saveState.style.color = kind === "error" || kind === "conflict" || kind === "workspace" ? "#eb5757" : "";
}

function scheduleSave(delay = 650, undoGroup = null) {
  const body = state.page?.body || "";
  if (state.conflict) pageHistory.reset(body);
  else pageHistory.record(body, undoGroup);
  ++state.editRevision;
  state.dirty = true;
  if (!state.conflict && !state.workspaceStale) updateSaveState("saving");
  clearTimeout(state.saveTimer);
  state.saveTimer = setTimeout(() => savePage(), delay);
}

// These are the fields a PUT may replace. Clone tags so the payload remains
// an immutable snapshot even when the editor changes during the request.
function editableFields(p) {
  return {
    title: p.title || "",
    icon: p.icon || "",
    tags: [...(p.tags || [])],
    body: p.body || "",
  };
}

function sameTags(a, b) {
  return a.length === b.length && a.every((tag, i) => tag === b[i]);
}

function sameFields(a, b) {
  return a && b && a.title === b.title && a.icon === b.icon &&
    a.body === b.body && sameTags(a.tags, b.tags);
}

function currentPayload(force) {
  const p = state.page;
  return {
    path: p.path, ...editableFields(p),
    expectMod: force ? 0 : p.modTime,
    expectRevision: force ? "" : p.revision || "",
    requireExisting: true,
    previewLinks: true,
  };
}

function sameSession(epoch, path) {
  return state.pageEpoch === epoch && state.page?.path === path;
}

/**
 * A touch is quiet only when every editable field still matches the last
 * acknowledged page. The body alone cannot distinguish a metadata edit.
 */
async function provedQuiet(path, epoch) {
  if (!sameSession(epoch, path)) return false;
  try {
    const data = await api("/api/page?path=" + encodeURIComponent(path));
    if (!sameSession(epoch, path)) return false;
    // Never adopt a different content revision based on the parsed editable
    // fields alone: unknown frontmatter or other bytes may have changed.
    if (state.page.revision
      ? state.page.revision !== data.page.revision
      : !sameFields(editableFields(data.page), state.savedFields)) return false;
    state.page.revision = data.page.revision;
    state.page.modTime = data.page.modTime;
    state.page.size = data.page.size;
    return true;
  } catch {
    return false;
  }
}

/**
 * A single promise represents the entire save queue. Every caller, including
 * navigation, waits for the same drain. No page can be reported as saved merely
 * because an earlier generation was acknowledged.
 */
function savePage({ force = false } = {}) {
  if (state.workspaceStale) return Promise.resolve(false);
  if (state.relocationPromise) {
    const pending=state.relocationPromise, epoch=state.pageEpoch;
    return pending.then(() => {
      if (state.relocationPromise===pending) state.relocationPromise=null;
      return epoch===state.pageEpoch ? savePage({force}) : false;
    },() => {
      if (state.relocationPromise===pending)state.relocationPromise=null;
      return epoch===state.pageEpoch ? savePage({force}) : false;
    });
  }
  if (state.viewPromise) {
    const pending = state.viewPromise;
    const epoch = state.pageEpoch;
    return pending.then(() => {
      if (state.viewPromise === pending) state.viewPromise = null;
      return epoch === state.pageEpoch ? savePage({ force }) : false;
    }, () => false);
  }
  if (state.savePromise) {
    // Keep my version is an explicit decision. If a write is still finishing,
    // apply that decision only to the same editor session and only if necessary.
    if (force) {
      const epoch = state.pageEpoch;
      return state.savePromise.then((ok) =>
        !ok && state.pageEpoch === epoch ? savePage({ force: true }) : ok);
    }
    return state.savePromise;
  }
  if (!state.page || (!state.dirty && !force)) return Promise.resolve(true);
  if (state.conflict && !force) return Promise.resolve(false);
  state.saving = true;
  state.savePromise = drainSaves(force).finally(() => {
    state.saving = false;
    state.savePromise = null;
  });
  return state.savePromise;
}

async function flushPendingSave() {
  if (!state.page) return true;
  finishActiveCell();
  if (!(await savePage())) return false;
  // A microtask may have queued another edit as the previous drain finished.
  if (state.dirty) return flushPendingSave();
  return true;
}

// Database view settings modify the active Markdown file just like a body
// save. Serialize both lanes and acknowledge only the exact revision returned
// by the server, without replacing newer local description/title edits.
async function saveDatabaseView(path, patch) {
  const epoch = state.pageEpoch;
  if (!sameSession(epoch, path)) throw new Error("Database page changed");
  if (!(await flushPendingSave()) || !sameSession(epoch, path)) {
    throw new Error("Save the current page before changing its view");
  }
  if (state.viewPromise || state.savePromise) return saveDatabaseView(path, patch);
  const revision = state.page.revision || "";
  const pending = api("/api/db", {
    method: "POST", body: { path, ...patch, expectRevision: revision },
  }).then((data) => {
    if (sameSession(epoch, path) && data.page) {
      state.page.revision = data.page.revision;
      state.page.modTime = data.page.modTime;
      state.page.size = data.page.size;
      state.page.props = data.page.props;
      state.savedFields = editableFields(data.page);
    }
    return data.database;
  }).catch((err) => {
    if (sameSession(epoch, path) && err instanceof ApiError && err.code === "conflict") showConflict();
    throw err;
  });
  state.viewPromise = pending;
  try {
    return await pending;
  } finally {
    if (state.viewPromise === pending) state.viewPromise = null;
    if (state.externalPending) checkObservedPage();
  }
}

async function drainSaves(force) {
  const epoch = state.pageEpoch;
  let retried = false;
  while (state.page && state.pageEpoch === epoch && (state.dirty || force)) {
    clearTimeout(state.saveTimer);
    state.saveTimer = 0;
    if (state.conflict && !force) return false;
    updateSaveState("saving");
    const payload = currentPayload(force);
    const prevPath = payload.path;
    try {
      const res = await api("/api/page", { method: "PUT", body: payload });
      if (!sameSession(epoch, prevPath)) return false;

      // Only adopt acknowledged metadata if it was not changed since this
      // request was sent. Keep the current body (including cursor-sensitive
      // whitespace) while using the server's new path and modification time.
      const local = editableFields(state.page);
      const acknowledged = editableFields(res.page);
      const newer = !sameFields(local, payload);
      state.page = {
        ...state.page,
        ...res.page,
        body: local.body,
        title: local.title !== payload.title ? local.title : res.page.title,
        icon: local.icon !== payload.icon ? local.icon : res.page.icon,
        tags: !sameTags(local.tags, payload.tags) ? local.tags : res.page.tags,
      };
      state.savedFields = acknowledged;
      state.dirty = newer;
      // An independent writer can change the file after our write completes
      // but before its HTTP response reaches this tab. An event during that
      // interval is not settled by the older response.
      if (state.workspaceStale) return false;
      if (state.externalPending) {
        updateSaveState("checking");
        if (!(await verifyAcknowledgedPage(epoch, res.page.path))) return false;
      }
      state.conflict = false;
      hideBanner();
      state.backlinks = res.backlinks || [];
      if (res.renamed) {
        receiveLinkPlan(res);
        history.replaceState(null, "", "#" + encodeURI(res.page.path));
        refreshTree();
        if (state.db && state.page.type === "database") {
          state.db.path = res.page.path;
          state.db._refresh?.();
        }
      }
      updateSaveState(newer ? "saving" : "saved");
      renderMeta();
      renderBacklinks();
      renderCrumbs();
      markActiveRow();
      state.recentPages = [
        { path: res.page.path, title: res.page.title, dir: dirOf(res.page.path), updated: res.page.updated },
        ...state.recentPages.filter((r) => r.path !== res.page.path && r.path !== prevPath),
      ].slice(0, 10);
      renderSideRecent();
      refreshCalendar();
      // A subsequent write must use the newly acknowledged path and stamp,
      // never the old force flag or revision.
      force = false;
      retried = false;
    } catch (err) {
      if (!sameSession(epoch, prevPath)) return false;
      state.dirty = true;
      if (err instanceof ApiError && err.code === "workspace_changed") {
        showWorkspaceChanged();
      } else if (err instanceof ApiError && err.code === "conflict") {
        if (!retried && !force && (await provedQuiet(prevPath, epoch))) {
          retried = true;
          continue;
        }
        showConflict();
      } else {
        updateSaveState("error");
        toast(err.message, "error");
      }
      // Do not spin or discard anything after failure. A later explicit save
      // (or edit, for transient errors) can retry the current editor contents.
      clearTimeout(state.saveTimer);
      state.saveTimer = 0;
      return false;
    }
  }
  return state.pageEpoch === epoch && !state.dirty;
}

function showConflict() {
  state.conflict = true;
  // Do not retain pre-conflict snapshots across an external revision.
  pageHistory.reset(state.page?.body || "");
  updateSaveState("conflict");
  el.banner.classList.remove("hidden");
  el.banner.innerHTML = `<span>This file was changed on disk.</span><span class="spacer"></span>
    <button data-act="reload">Reload file</button>
    <button data-act="keep">Keep my version</button>`;
  el.banner.querySelector('[data-act="reload"]').onclick = () => reloadFromDisk({ discard: true });
  el.banner.querySelector('[data-act="keep"]').onclick = () => savePage({ force: true });
}

function hideBanner() {
  el.banner.classList.add("hidden");
  el.banner.innerHTML = "";
}

/* --------------------------------------------------------------- bindings */

function bindChrome() {
  $("#collapse-btn").innerHTML = icon("panel");
  $("#show-sidebar").innerHTML = icon("panel");
  $("#page-menu").innerHTML = icon("more");
  $("#calendar-btn").innerHTML = icon("calendar");
  $("#reveal-btn").innerHTML = icon("folder-open");
  $("#theme-btn").innerHTML = icon("moon");
  $("#collapse-btn").onclick = () => setSidebar(false);
  $("#show-sidebar").onclick = () => setSidebar(true);
  $("#theme-btn").onclick = toggleTheme;
  $("#reveal-btn").onclick = () =>
    api("/api/reveal", { method: "POST", body: { path: "" } }).catch((e) => toast(e.message, "error"));
  $("#search-btn").onclick = () => openPalette();
  $("#calendar-btn").onclick = () => toggleCalendar();
  $("#new-page-btn").onclick = () => createPage();
  $("#new-folder-btn").onclick = () => createFolder();
  $("#page-menu").dataset.opensMenu = "1";
  $("#ws-btn").dataset.opensMenu = "1";
  $("#page-menu").onclick = (e) => {
    const r = e.currentTarget.getBoundingClientRect();
    openPageMenu(r.right - 210, r.bottom + 4, state.page?.path);
  };
  $("#ws-btn").onclick = (e) => {
    const r = e.currentTarget.getBoundingClientRect();
    openWorkspaceMenu(r.left, r.bottom + 4);
  };
  el.tree.addEventListener("click", (e) => {
    const row = e.target.closest(".tree-row");
    if (!row) return;
    const path = row.dataset.path;
    const isDir = row.dataset.dir === "1";
    if (e.target.closest(".row-more")) {
      const r = e.target.closest(".row-more").getBoundingClientRect();
      openPageMenu(r.right - 200, r.bottom + 4, path, isDir);
      return;
    }
    if (isDir) toggleFolder(path);
    else openPage(path);
  });
  el.tree.addEventListener("contextmenu", (e) => {
    const row = e.target.closest(".tree-row");
    if (!row) return;
    e.preventDefault();
    openPageMenu(e.clientX, e.clientY, row.dataset.path, row.dataset.dir === "1");
  });
  $("#link-review-btn").onclick = () => reviewLinkUpdates();
  // drag pages and folders onto folders
  el.tree.addEventListener("dragstart", (e) => {
    const row = e.target.closest(".tree-row");
    if (!row) return;
    e.dataTransfer.setData("text/collector-path", row.dataset.path);
    e.dataTransfer.effectAllowed = "move";
  });
  const isDropRow = (t) => {
    const row = t.closest?.(".tree-row");
    return row && (row.dataset.dir === "1" || row.dataset.path === "") ? row : null;
  };
  el.tree.addEventListener("dragover", (e) => {
    const row = isDropRow(e.target);
    if (!row) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "move";
    $$(".tree-row.drop-target", el.tree).forEach((r) => r.classList.remove("drop-target"));
    row.classList.add("drop-target");
  });
  el.tree.addEventListener("dragleave", () => {
    $$(".tree-row.drop-target", el.tree).forEach((r) => r.classList.remove("drop-target"));
  });
  el.tree.addEventListener("drop", async (e) => {
    const row = isDropRow(e.target);
    if (!row) return;
    e.preventDefault();
    row.classList.remove("drop-target");
    let src = e.dataTransfer.getData("text/collector-path");
    if (!src) return;
    const wasCurrent = state.page?.path === src;
    if (!(await flushPendingSave())) return;
    if (wasCurrent && state.page) src = state.page.path;
    try {
      await relocateInTree("/api/move", {path:src,dir:row.dataset.path});
      state.expanded.add(row.dataset.path);
      saveExpanded();
      await refreshTree();
      toast(`Moved to ${row.dataset.path || "workspace"}`);
    } catch (err) { toast(err.message,"error"); }
  });

  el.pageIcon.dataset.opensMenu = "1";
  el.pageIcon.onclick = (e) => {
    if (!state.page) return;
    const r = e.currentTarget.getBoundingClientRect();
    openEmojiPicker(r.left, r.bottom + 6);
  };
  el.title.addEventListener("input", () => {
    if (!state.page) return;
    const t = el.title.textContent.replace(/\u200b/g, "").replace(/\n/g, " ").trim();
    state.page.title = t;
    setTitle(t || "Untitled");
    scheduleSave(900);
  });
  el.title.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      el.title.blur();
    }
  });
  el.title.addEventListener("blur", () => {
    if (!state.page) return;
    if (!el.title.textContent.trim()) {
      el.title.textContent = "Untitled";
      if (state.page.title !== "Untitled") {
        state.page.title = "Untitled";
        scheduleSave();
      }
    }
    if (state.dirty) savePage();
  });
  el.title.addEventListener("paste", (e) => {
    e.preventDefault();
    const text = (e.clipboardData?.getData("text") || "").replace(/\s+/g, " ");
    document.execCommand("insertText", false, text);
  });

  $("#resizer").addEventListener("mousedown", (e) => {
    e.preventDefault();
    const startX = e.clientX;
    const startW = state.sidebarWidth;
    const move = (ev) => {
      const w = Math.min(460, Math.max(200, startW + ev.clientX - startX));
      setSidebarWidth(w, false);
    };
    const up = () => {
      window.removeEventListener("mousemove", move);
      window.removeEventListener("mouseup", up);
      api("/api/config", { method: "POST", body: { sidebarWidth: state.sidebarWidth } }).catch(() => {});
    };
    window.addEventListener("mousemove", move);
    window.addEventListener("mouseup", up);
  });
  $("#resizer").addEventListener("dblclick", () => {
    setSidebarWidth(264, true);
  });

  document.addEventListener("click", (e) => {
    if (menu && !menu.contains(e.target) && !e.target.closest("[data-opens-menu]")) closeMenu();
    if (slash.open && slash.node && !slash.node.contains(e.target) && e.target !== el.editor) closeSlash();
    if (linker.open && linker.node && !linker.node.contains(e.target) && e.target !== el.editor) closeLinker();
  });
  window.addEventListener("resize", () => {
    if (slash.open) closeSlash();
    if (linker.open) closeLinker();
  });

  window.addEventListener("beforeunload", (e) => {
    if (state.dirty || state.saving || state.viewPromise || state.relocationPromise) {
      // A closing browser cannot promise delivery of an asynchronous PUT.
      // Warn before discarding; never race a pending save with a stale stamp.
      e.preventDefault();
      e.returnValue = "";
    }
  });
  window.addEventListener("pagehide", (event) => {
    if (!event.persisted && state.dirty && state.page && !state.saving && !state.viewPromise && !state.relocationPromise && !state.conflict && !state.workspaceStale) {
      try {
        fetch(`/api/page?t=${encodeURIComponent(TOKEN)}`, {
          method: "PUT",
          headers: { "Content-Type": "application/json", ...requestHeaders() },
          body: JSON.stringify(currentPayload(false)),
          keepalive: true,
        });
      } catch {}
    }
  });
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "hidden" && state.dirty) savePage();
  });
}

function setSidebar(open) {
  document.body.classList.toggle("sidebar-hidden", !open);
  $("#show-sidebar").classList.toggle("hidden", open);
  localStorage.setItem("collector-sidebar", open ? "1" : "0");
}

function setSidebarWidth(w, persist = true) {
  state.sidebarWidth = w;
  document.documentElement.style.setProperty("--sidebar-w", w + "px");
  if (persist) api("/api/config", { method: "POST", body: { sidebarWidth: w } }).catch(() => {});
}

/**
 * Anything that rewrites the body goes through here: the hidden textarea is the
 * string buffer, the rendered page is the view. A change that did not come from
 * the block editor re-renders the page and puts the caret back.
 */
function commitBody(next, { fromBlock = false, rerender = false, undoGroup = null } = {}) {
  if (!state.page || next === state.page.body) return;
  state.page.body = next;
  el.editor.value = next;
  scheduleSave(650, undoGroup);
  if (!fromBlock) blocks?.refresh(rerender);
}

function applyPageHistory(redo = false) {
  if (!state.page) return;
  if (state.conflict) {
    toast("Resolve the disk conflict before undoing or redoing edits.", "error");
    return;
  }
  finishActiveCell();
  const previous = state.page.body || "";
  const next = pageHistory.step(redo);
  if (next === null) return;
  // Restore the changed region, not the text from an unrelated focused block.
  let first = 0;
  while (first < previous.length && first < next.length && previous[first] === next[first]) first++;
  let suffix = 0;
  while (suffix < previous.length - first && suffix < next.length - first &&
    previous[previous.length - 1 - suffix] === next[next.length - 1 - suffix]) suffix++;
  const caret = next.length - suffix;
  const y = el.scroller.scrollTop;
  closeLinker();
  closeSlash();
  closeMenu();
  state.page.body = next;
  el.editor.value = next;
  el.editor.setSelectionRange(caret, caret);
  // History has already stepped to this body; scheduleSave won't record it
  // as a new edit or discard the redo stack. R04's revision guard still runs.
  scheduleSave();
  if (state.page.type === "database") {
    const desc = $("#db-desc textarea");
    if (desc) {
      desc.value = next;
      desc.setSelectionRange(caret, caret);
      autoResize(desc);
    } else renderDbDescription();
  } else blocks?.refresh(true);
  el.scroller.scrollTop = y;
  renderMeta();
}

function pageHistoryTarget(target) {
  if (!state.page || state.workspaceSwitching || overlay || document.querySelector("dialog[open], .scrim")) return false;
  if (target?.closest?.(".block-edit, .cell-editing, .db-desc-input, #editor")) return true;
  if (target?.closest?.("#db-view")) return false;
  // Search, title, metadata and other form fields retain their native undo.
  if (target?.closest?.("input:not([type=checkbox]), textarea, [contenteditable=true], [contenteditable=plaintext-only], select")) return false;
  return target === document.body || target === document.documentElement ||
    !!target?.closest?.("#page, #page-menu");
}

function bindPageHistory() {
  document.addEventListener("keydown", (e) => {
    if (!(e.metaKey || e.ctrlKey) || e.altKey || e.isComposing || !pageHistoryTarget(e.target)) return;
    const k = e.key.toLowerCase();
    if (k !== "z" && k !== "y") return;
    e.preventDefault();
    e.stopImmediatePropagation();
    applyPageHistory(k === "y" || e.shiftKey);
  }, true);
  // Native Edit-menu commands in a webview can arrive as beforeinput instead
  // of a keydown. Respect regular field undo outside the page body.
  document.addEventListener("beforeinput", (e) => {
    if (!e.cancelable || !pageHistoryTarget(e.target) ||
        !["historyUndo", "historyRedo"].includes(e.inputType)) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    applyPageHistory(e.inputType === "historyRedo");
  }, true);
}

function bindEditor() {
  bindPageHistory();
  const ta = el.editor;

  // Files dragged in from Finder become attachments, not a URL and not lost.
  for (const zone of [el.preview].filter(Boolean)) {
    zone.addEventListener("dragover", (e) => {
      if (!e.dataTransfer?.types?.includes("Files") || !state.page) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = "copy";
      zone.classList.add("drop-file");
    });
    zone.addEventListener("dragleave", () => zone.classList.remove("drop-file"));
    zone.addEventListener("drop", (e) => {
      const files = [...(e.dataTransfer?.files || [])];
      zone.classList.remove("drop-file");
      if (!files.length || !state.page) return;
      e.preventDefault();
      dropFiles(files, caretTarget());
    });
  }
  el.editor.maxLength = 10_000_000;
  // The rendered page is the editor. `el.editor` is only a string buffer that
  // keeps the offset math (slash menu, link picker, attachments) unchanged.
  blocks = initBlocks({
    host: el.preview,
    body: () => state.page?.body ?? "",
    commit: (next, fromBlock, undoGroup) => commitBody(next, { fromBlock, undoGroup }),
    render: () => renderPreview(),
    mirror: () => el.editor,
    editable: () => !!state.page && state.page.type !== "database",
    key: (e) => handlePopupKeys(e),
    caret: (pos) => {
      el.editor.setSelectionRange(pos, pos);
      if (!updateLinkerFromInput()) updateSlashFromInput();
    },
  });
  initEvents({
    host: el.preview,
    source: () => state.page?.body ?? "",
    commit: commitBody,
    menu: (x, y, items) => openMenu(x, y, items),
  });
  initCells({
    source: () => state.page?.body ?? "",
    render: (md) => renderInline(md, mdCtx()),
    commit: commitBody,
    // Escape in a cell leaves the table and writes under it.
    under: (line) => blocks?.openBlank(line),
    // Deleting the table leaves the caret where it stood.
    caretAt: (line) => blocks?.openAtLine(line, 0),
    // Re-render after a row/column change, keeping the reader where they were.
    refresh: () => {
      const y = el.scroller.scrollTop;
      renderPreview();
      el.scroller.scrollTop = y;
    },
    menu: (x, y, items) => openMenu(x, y, items, { className: "popover table-menu", search: true }),
  });
  // Only programs write to this textarea now, so its input event means "the
  // model changed behind the view's back": render, then restore the caret.
  ta.addEventListener("input", () => {
    if (!state.page) return;
    state.page.body = ta.value;
    scheduleSave();
    blocks?.refresh(true);
    if (!updateLinkerFromInput()) updateSlashFromInput();
  });
  ta.addEventListener("keydown", handlePopupKeys);
  ta.addEventListener("paste", (e) => {
    const text = e.clipboardData?.getData("text") || "";
    const s = ta.selectionStart;
    const selected = ta.value.slice(s, ta.selectionEnd);
    if (selected && /^https?:\/\/\S+$/i.test(text.trim())) {
      e.preventDefault();
      ta.setRangeText(`[${selected}](${text.trim()})`, s, ta.selectionEnd, "end");
      ta.dispatchEvent(new Event("input", { bubbles: true }));
    }
  });
  el.preview.addEventListener("contextmenu", (e) => {
    const cell = e.target.closest(".md td[data-line], .md th[data-line]");
    // While a cell is open the pointer belongs to that cell, not to the row.
    if (!cell || document.querySelector("td.cell-editing")) return;
    e.preventDefault();
    closeMenu();
    openCellMenu(cell, { x: e.clientX, y: e.clientY });
  });
  // One handle that tracks the hovered row — the header row's included, since a
  // table whose first row has no handle reads as a table whose menu is broken.
  el.preview.addEventListener("mousemove", (e) => {
    const cell = e.target.closest(".md td[data-line], .md th[data-line]");
    if (!cell) return scheduleGripHide();
    showRowGrip(cell);
    // A header cell is the column's name, so it carries the column's handle
    // above it as well as the row handle at its left.
    if (cell.tagName === "TH") showColGrip(cell);
    else hideColGrip();
  });
  el.preview.addEventListener("mouseleave", () => scheduleGripHide());
  el.scroller.addEventListener("scroll", () => {
    hideRowGrip();
    hideColGrip();
  }, { passive: true });

  el.preview.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && e.target.closest?.("[data-wiki], [data-md]")) {
      e.preventDefault();
      e.target.click();
    }
  });

  el.preview.addEventListener("click", async (e) => {
    const codeBtn = e.target.closest(".md-code-copy, .md-code-lang");
    if (codeBtn) {
      e.preventDefault();
      if (codeBtn.classList.contains("md-code-copy")) copyCode(codeBtn);
      else openCodeLangMenu(codeBtn);
      return;
    }
    const fileCard = e.target.closest("[data-file]");
    if (fileCard) {
      e.preventDefault();
      const target = resolveRelative(state.page?.path || "", fileCard.dataset.file);
      if (target) openVaultFile(target);
      else toast("Invalid local attachment path", "error");
      return;
    }
    const check = e.target.closest('input[type="checkbox"][data-task]');
    if (check) {
      const idx = Number(check.dataset.task);
      state.page.body = toggleTask(state.page.body, idx);
      el.editor.value = state.page.body;
      markDirtyAndSave();
      renderPreview();
      return;
    }
    const wiki = e.target.closest("[data-wiki]");
    if (wiki) {
      e.preventDefault();
      openWiki(wiki.dataset.wiki);
      return;
    }
    const md = e.target.closest("[data-md]");
    if (md) {
      e.preventDefault();
      const target = resolveRelative(state.page?.path || "", md.dataset.md);
      if (target) openPage(target);
      else toast("Invalid local page path", "error");
      return;
    }
    const ext = e.target.closest("[data-external]");
    if (ext) {
      e.preventDefault();
      api("/api/open-external", { method: "POST", body: { url: ext.getAttribute("href") } }).catch((err) =>
        toast(err.message, "error")
      );
      return;
    }
    // A rendered table cell knows which markdown cell it came from, so clicking
    // it edits that cell in place (see cells.js).
    // A table cell is the unit of editing inside a table (cells.js); every
    // other block is edited by blocks.js, which listens on the same element.
    const mdCell = e.target.closest(".md td[data-line], .md th[data-line]");
    // Shift-click marks blocks (blocks.js); it is not a click into a cell.
    if (mdCell && !e.shiftKey) startCellEdit(mdCell, { x: e.clientX, y: e.clientY });
  });
}

function markDirtyAndSave() {
  state.dirty = true;
  scheduleSave();
}

async function openWiki(target) {
  const workspace = state.workspace, epoch = state.pageEpoch;
  try {
    const res = await api("/api/resolve?target=" + encodeURIComponent(target));
    if (state.workspace !== workspace || state.pageEpoch !== epoch || res.workspace !== workspace) return;
    if (res.found) return openPage(res.path);
    if (res.status === "ambiguous") {
      showLinkChoices(target, res.candidates || [], workspace);
    } else toast(res.status === "invalid" ? "Invalid wiki path" : `No page named “${target}”`, "error");
  } catch (err) { toast(err.message, "error"); }
}

function linkDialog(title, description) {
  const modal = document.createElement("dialog");
  modal.className = "trash-dialog palette link-diagnostics";
  modal.setAttribute("aria-label", title);
  modal.innerHTML = `<header class="trash-head"><div><h2></h2><p></p></div><button class="btn-ghost" data-close>Close</button></header>
    <div class="trash-list"></div><div class="trash-status" role="status" aria-live="polite"></div>`;
  $("h2",modal).textContent = title;
  $("p",modal).textContent = description;
  const close = $("[data-close]",modal);
  close.onclick = () => modal.close();
  modal.addEventListener("close",() => modal.remove(),{once:true});
  document.body.appendChild(modal);
  modal.showModal();
  close.focus();
  return modal;
}

function candidateButtons(container, candidates, modal, workspace) {
  for (const candidate of candidates || []) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "btn-ghost link-candidate";
    b.textContent = candidate.path;
    b.setAttribute("aria-label", "Open " + candidate.path);
    b.onclick = () => {
      if (workspace !== state.workspace) return;
      modal.close();
      openPage(candidate.path);
    };
    container.append(b);
  }
}

function showLinkChoices(target, candidates, workspace) {
  const modal = linkDialog("Choose a page", `“${target}” matches several pages. Choose the intended path; the link itself is unchanged.`);
  candidateButtons($(".trash-list", modal), candidates, modal, workspace);
}

async function openLinkDiagnostics() {
  if (!state.workspace || !(await flushPendingSave())) return;
  const workspace = state.workspace;
  const modal = linkDialog("Link diagnostics", "Scan saved Markdown for missing, ambiguous or invalid local references. External URLs are not checked.");
  const list = $(".trash-list", modal);
  const status = $(".trash-status", modal);
  status.textContent = "Scanning workspace…";
  try {
    const data = await api("/api/link-diagnostics");
    if (!modal.open || state.workspace !== workspace || data.workspace !== workspace) return;
    status.textContent = data.diagnostics.length
      ? `${data.diagnostics.length} local reference${data.diagnostics.length === 1 ? "" : "s"} need attention.`
      : "No unresolved local references.";
    for (const issue of data.diagnostics) {
      const row = document.createElement("div");
      row.className = "trash-row diagnostic-row";
      const detail = document.createElement("div");
      detail.className = "trash-detail";
      const title = document.createElement("div");
      title.className = "trash-path";
      title.textContent = issue.target;
      const subtitle = document.createElement("div");
      subtitle.className = "trash-time";
      subtitle.textContent = `${issue.status} · ${issue.kind} · ${issue.source}:${issue.line}`;
      detail.append(title,subtitle);
      if (issue.candidates?.length) {
        const candidates = document.createElement("div");
        candidates.className = "diagnostic-candidates";
        candidateButtons(candidates,issue.candidates,modal,workspace);
        detail.append(candidates);
      }
      const open = document.createElement("button");
      open.type = "button";
      open.className = "btn-primary";
      open.textContent = "Open source";
      open.setAttribute("aria-label",`Open source ${issue.source} line ${issue.line}`);
      open.onclick = () => {
        if (state.workspace !== workspace) return;
        modal.close();
        openPage(issue.source,{line:issue.line-1});
      };
      row.append(detail,open);
      list.append(row);
    }
  } catch (err) { status.textContent = err.message; }
}

function relocatedPath(path, moves) {
  let result = path;
  for (const m of moves || []) {
    if (result === m.from) result = m.to;
    else if (m.directory && result.startsWith(m.from + "/")) result = m.to + result.slice(m.from.length);
  }
  return result;
}

function renderLinkPlanButton() {
  const button = $("#link-review-btn");
  if (!button) return;
  const n = state.pendingLinkPlans.size;
  button.classList.toggle("hidden", !n);
  button.textContent = n ? `Review links (${n})` : "Review links";
}

function receiveLinkPlan(res) {
  if (res.supersededLinkPlan) state.pendingLinkPlans.delete(res.supersededLinkPlan);
  if (res.linkWarning) toast(res.linkWarning, "error");
  if (res.linkPlan?.workspace === state.workspace) {
    state.pendingLinkPlans.set(res.linkPlan.id, res.linkPlan);
    toast("Link updates available. Review links before changing any notes.");
  }
  renderLinkPlanButton();
}

// A folder move can relocate the active descendant even though the returned
// object is the folder. Keep the editor bound to its new path without replacing
// text typed while the request was in flight. Saves wait for this operation.
async function relocateInTree(endpoint, payload) {
  const workspace = state.workspace, current = state.page?.path, title = state.page?.title, epoch = state.pageEpoch;
  const pending = api(endpoint, {method:"POST",body:{...payload,previewLinks:true}}).then(res => {
    if (state.workspace !== workspace) return res;
    const moves = res.moves || [];
    if (state.page && state.pageEpoch === epoch && state.page.path === current) {
      const next = relocatedPath(current,moves);
      if (next !== current) {
        state.page.path = next;
        if (!res.isDir && res.page?.path === next) {
          const changed=state.page.revision && state.page.revision!==res.page.revision;
          if (state.page.title === title) {
            state.page.title = res.page.title;
            el.title.textContent = res.page.title;
            setTitle(res.page.title);
          }
          if (changed) showConflict();
          else {
            state.page.revision = res.page.revision;
            state.page.modTime = res.page.modTime;
            state.savedFields = editableFields(res.page);
          }
        }
        if (state.db) {
          state.db.path=next;
          state.db._refresh?.();
        }
        history.replaceState(null,"","#"+encodeURI(next));
        renderCrumbs();
        markActiveRow();
      }
    }
    state.expanded = new Set([...state.expanded].map(p=>relocatedPath(p,moves)));
    saveExpanded();
    receiveLinkPlan(res);
    return res;
  });
  state.relocationPromise=pending;
  try { return await pending; }
  finally { if(state.relocationPromise===pending)state.relocationPromise=null; }
}

function reviewLinkUpdates() {
  const plan = [...state.pendingLinkPlans.values()].at(-1);
  if (!plan || plan.workspace !== state.workspace) return;
  const count=plan.files.reduce((n,file)=>n+file.changes.length,0);
  const modal=linkDialog("Review link updates",
    `${count} proposed reference change${count===1?"":"s"} in ${plan.files.length} note${plan.files.length===1?"":"s"}. Nothing is rewritten until you approve.`);
  const list=$(".trash-list",modal),status=$(".trash-status",modal), close=$("[data-close]",modal);
  let busy=false;
  modal.addEventListener("cancel",e=>{if(busy)e.preventDefault()});
  const summary=document.createElement("p");
  summary.className="trash-time";
  summary.textContent=plan.moves.map(m=>m.from+" → "+m.to).join(" · ");
  list.append(summary);
  for (const file of plan.files) {
    const row=document.createElement("div");row.className="link-rewrite-file";
    const name=document.createElement("h3");name.textContent=file.path;row.append(name);
    for (const change of file.changes) {
      const p=document.createElement("div");p.className="link-rewrite-change";
      const line=document.createElement("span");line.className="trash-time";line.textContent=`Line ${change.line} · ${change.kind}`;
      const old=document.createElement("code");old.textContent=change.before;
      const arrow=document.createElement("span");arrow.textContent=" → ";
      const next=document.createElement("code");next.textContent=change.after;
      p.append(line,document.createElement("br"),old,arrow,next);row.append(p);
    }
    list.append(row);
  }
  for (const skipped of plan.skipped||[]) {
    const p=document.createElement("p");p.className="trash-time";
    p.textContent=`Not changed: ${skipped.path}:${skipped.line} “${skipped.target}” — ${skipped.reason}`;
    list.append(p);
  }
  const actions=document.createElement("div");actions.className="link-rewrite-actions";
  const discard=document.createElement("button");discard.className="btn-ghost";discard.textContent="Keep links unchanged";
  const apply=document.createElement("button");apply.className="btn-primary";apply.textContent="Update links";apply.disabled=!count;
  actions.append(discard,apply);modal.append(actions);
  const forget=()=>{state.pendingLinkPlans.delete(plan.id);renderLinkPlanButton();};
  discard.onclick=async()=>{
    discard.disabled=true;apply.disabled=true;
    try {await api("/api/link-updates/discard",{method:"POST",body:{id:plan.id,workspace:plan.workspace}});}
    catch(err){status.textContent=err.message;}
    forget();modal.close();
  };
  apply.onclick=async()=>{
    busy=true;close.disabled=true;apply.disabled=true;discard.disabled=true;
    try {
      if (!(await flushPendingSave())||state.workspace!==plan.workspace) {
        status.textContent="Resolve pending edits before updating links.";apply.disabled=false;discard.disabled=false;return;
      }
      const res=await api("/api/link-updates/apply",{method:"POST",body:{id:plan.id,workspace:plan.workspace}});
      forget();
      status.textContent=res.indexWarning||`Updated ${res.updated} of ${res.results.length} notes.`;
      for (const r of res.results.filter(r=>r.status!=="updated")) {
        const line=document.createElement("div");line.className="link-rewrite-result";
        line.textContent=`${r.path}: ${r.status}${r.error?" — "+r.error:" (unchanged)"}`;
        list.append(line);
      }
      if (res.updated>0&&state.workspace===plan.workspace) {
        await refreshTree();
        const current=state.page?.path;
        if (res.results.some(r=>r.path===current&&r.status==="updated")) await reloadFromDisk();
        else if (current) {
          try {
            const data=await api("/api/page?path="+encodeURIComponent(current));
            if(state.page?.path===current && state.workspace===plan.workspace) {
              state.backlinks=data.backlinks||[];renderBacklinks();
            }
          } catch {}
        }
      }
      discard.textContent="Close";discard.disabled=false;discard.onclick=()=>modal.close();
    } catch(err) {
      forget();status.textContent=err.message+" — check saved files before retrying.";
      discard.textContent="Close";discard.disabled=false;discard.onclick=()=>modal.close();
    } finally {busy=false;close.disabled=false;}
  };
}

/** Keys that belong to the slash menu and the link picker, while they are open. */
function handlePopupKeys(e) {
  if (linker.open) {
    const n = linker.items.length;
    if (e.key === "ArrowDown" || (e.key === "Tab" && !e.shiftKey)) {
      e.preventDefault();
      if (n) linker.sel = (linker.sel + 1) % n;
      renderLinkerSelection();
      return true;
    }
    if (e.key === "ArrowUp" || (e.key === "Tab" && e.shiftKey)) {
      e.preventDefault();
      if (n) linker.sel = (linker.sel - 1 + n) % n;
      renderLinkerSelection();
      return true;
    }
    if (e.key === "Enter") {
      // With nothing to pick, let the newline through instead of eating it.
      if (linker.items.length) {
        e.preventDefault();
        applyLinker(linker.items[linker.sel]);
        return true;
      }
      closeLinker();
    }
    if (e.key === "Escape") {
      e.preventDefault();
      closeLinker();
      return true;
    }
  }
  if (slash.open) {
    if (e.key === "ArrowDown" || (e.key === "Tab" && !e.shiftKey)) {
      e.preventDefault();
      slash.sel = (slash.sel + 1) % slash.items.length;
      renderSlashSelection();
      return true;
    }
    if (e.key === "ArrowUp" || (e.key === "Tab" && e.shiftKey)) {
      e.preventDefault();
      slash.sel = (slash.sel - 1 + slash.items.length) % slash.items.length;
      renderSlashSelection();
      return true;
    }
    if (e.key === "Enter") {
      e.preventDefault();
      applySlash(slash.items[slash.sel]);
      return true;
    }
    if (e.key === "Escape") {
      e.preventDefault();
      closeSlash();
      return true;
    }
  }

  return false;
}

/* --------------------------------------------------------------- slash UI */

const SLASH_ITEMS = [
  {
    key: "text",
    label: "Text",
    desc: "A block of text, line breaks and all",
    icon: "¶",
    // A text block is a paragraph, and a paragraph is a run of non-blank lines:
    // Enter inside one keeps the line in the block, so a long text or a paste
    // from another document is one block rather than one block per line. A
    // blank line still ends it — that is what a blank line means in markdown.
    block: true,
    template: "",
    match: ["text", "paragraph", "para", "body", "prose", "plain", "p"],
  },
  { key: "h1", label: "Heading 1", desc: "Title", icon: "H1", template: "# ", match: ["h1", "heading", "title", "#"] },
  { key: "h2", label: "Heading 2", desc: "Section", icon: "H2", template: "## ", match: ["h2", "heading", "##"] },
  { key: "h3", label: "Heading 3", desc: "Subsection", icon: "H3", template: "### ", match: ["h3", "heading", "###"] },
  { key: "bullet", label: "Bulleted list", desc: "•", icon: "•", template: "- ", match: ["bullet", "list", "ul", "-"] },
  { key: "number", label: "Numbered list", desc: "1.", icon: "1.", template: "1. ", match: ["number", "ordered", "list", "ol"] },
  {
    key: "todo",
    label: "To-do",
    desc: "Checkbox",
    icon: "☑",
    template: "- [ ] ",
    match: ["todo", "task", "checkbox", "check"],
  },
  { key: "quote", label: "Quote", desc: "│", icon: "❝", template: "> ", match: ["quote", "blockquote", ">"] },
  {
    key: "callout",
    label: "Callout",
    desc: "Highlighted note",
    icon: "💡",
    template: "> [!note]\n> ",
    caret: 13,
    match: ["callout", "note", "tip", "warning"],
  },
  {
    key: "code",
    label: "Code block",
    desc: "```",
    icon: "</>",
    template: "```\n\n```",
    caret: 4,
    match: ["code", "snippet", "```"],
  },
  { key: "divider", label: "Divider", desc: "―", icon: "―", template: "\n---\n", match: ["divider", "rule", "hr", "---"] },
  {
    key: "table",
    label: "Table",
    desc: "3 × 3",
    icon: "▦",
    // A table is the one block you cannot Enter out of, so it comes with the
    // blank line under it already there to click into. And a table cannot
    // interrupt a paragraph — hence `block`, which keeps a blank line above.
    block: true,
    template: "| Column | Column | Column |\n| --- | --- | --- |\n|  |  |  |\n|  |  |  |\n",
    sel: [2, 8],
    match: ["table", "grid"],
  },
  {
    key: "events",
    label: "Events",
    desc: "One event, on the calendar",
    icon: "🗓",
    // A block construct, so it arrives with air around it, dated today, with the
    // description selected: type, and the event has a name.
    block: true,
    gen: () => eventsTemplate(),
    // The fence is text the moment it is inserted, but an event is a block with
    // three fields — so write it and put the caret in the description.
    after: () => {
      blocks?.commitNow();
      setTimeout(() => {
        const rows = [...el.preview.querySelectorAll(".md-events.single .ev")];
        const last = rows[rows.length - 1];
        if (last) editTitle(Number(last.dataset.evLine), { select: true });
      }, 90);
    },
    match: ["events", "event", "calendar", "agenda", "schedule", "date"],
  },
  { key: "link", label: "Link to page", desc: "[[", icon: "⧉", template: "[[", match: ["link", "page", "wikilink", "[["] },
  {
    key: "image",
    label: "Image",
    desc: "Upload or pick a file",
    icon: "🖼",
    action: () => attachFile("image"),
    match: ["image", "img", "picture", "photo", "upload"],
  },
  {
    key: "video",
    label: "Video",
    desc: "Upload or pick a file",
    icon: "▶",
    action: () => attachFile("video"),
    match: ["video", "movie", "clip", "media"],
  },
  {
    key: "audio",
    label: "Audio",
    desc: "Upload or pick a file",
    icon: "♪",
    action: () => attachFile("audio"),
    match: ["audio", "sound", "music", "mp3"],
  },
  {
    key: "file",
    label: "File",
    desc: "Upload a PDF or anything else",
    icon: "📎",
    action: () => attachFile("file"),
    match: ["file", "attachment", "pdf", "attach", "upload"],
  },
  {
    key: "bookmark",
    label: "Web bookmark",
    desc: "Paste a link",
    icon: "🔗",
    action: () => addBookmark(),
    match: ["bookmark", "web", "link", "url", "embed"],
  },
];

function slashQueryFromInput() {
  const ta = el.editor;
  const caret = ta.selectionStart;
  if (caret !== ta.selectionEnd) return null;
  const before = ta.value.slice(0, caret);
  const lineStart = before.lastIndexOf("\n") + 1;
  const line = before.slice(lineStart);
  const m = line.match(/^(\s*)\/([^\s/]*)$/);
  if (!m) return null;
  return { start: lineStart + m[1].length, query: m[2] };
}

function updateSlashFromInput() {
  const q = slashQueryFromInput();
  if (!q) {
    closeSlash();
    return;
  }
  const query = q.query.toLowerCase();
  const items = SLASH_ITEMS.filter(
    (it) => !query || it.label.toLowerCase().includes(query) || it.match.some((m) => m.includes(query))
  );
  if (!items.length) {
    closeSlash();
    return;
  }
  slash.open = true;
  slash.start = q.start;
  slash.query = q.query;
  slash.items = items;
  if (slash.sel >= items.length) slash.sel = 0;
  renderSlash();
}

function renderSlash() {
  if (!slash.node) {
    slash.node = document.createElement("div");
    slash.node.className = "slash-menu";
    document.body.appendChild(slash.node);
  }
  slash.node.innerHTML = slash.items
    .map(
      (it, i) =>
        `<button class="menu-item ${i === slash.sel ? "sel" : ""}" data-idx="${i}">
          <span class="si">${escapeHtml(it.icon)}</span>
          <span>${escapeHtml(it.label)}</span>
          <span class="desc">${escapeHtml(it.desc)}</span>
        </button>`
    )
    .join("");
  const coords = caretBox();
  const rect = slash.node.getBoundingClientRect();
  let top = coords.top + coords.height + 6;
  if (top + rect.height > window.innerHeight - 12) top = coords.top - rect.height - 6;
  slash.node.style.left = clampLeft(coords.left, rect.width) + "px";
  slash.node.style.top = clampTop(top, rect.height) + "px";
  $$("button[data-idx]", slash.node).forEach((b) => {
    b.onmousedown = (e) => e.preventDefault();
    b.onclick = () => applySlash(slash.items[Number(b.dataset.idx)]);
  });
}

function renderSlashSelection() {
  if (!slash.node) return;
  $$("button[data-idx]", slash.node).forEach((b) =>
    b.classList.toggle("sel", Number(b.dataset.idx) === slash.sel)
  );
}

function closeSlash() {
  slash.open = false;
  if (slash.node) {
    slash.node.remove();
    slash.node = null;
  }
}

const pad2 = (n) => String(n).padStart(2, "0");

const PLACEHOLDER = "New event";

/** One event, today, with its description selected. */
function eventsTemplate() {
  const d = new Date();
  const date = `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`;
  const line = date + " " + PLACEHOLDER;
  return { text: "```events\n" + line + "\n```", select: PLACEHOLDER };
}

function applySlash(item) {
  if (!item) return;
  const ta = el.editor;
  const end = slash.start + 1 + slash.query.length;
  if (item.action) {
    const target = insertTarget(slash.start, end);
    closeSlash();
    item.action(target);
    return;
  }
  ta.focus();
  const gen = item.gen ? item.gen() : null;
  let template = gen ? gen.text : item.template;
  if (item.block) {
    // A blank line above, unless the line is already blank: block constructs
    // like tables cannot interrupt a paragraph in ordinary markdown.
    const ls = ta.value.lastIndexOf("\n", slash.start - 1) + 1;
    const prefix = ta.value.slice(ls, slash.start);
    const above = ls > 1 ? ta.value.slice(ta.value.lastIndexOf("\n", ls - 2) + 1, ls - 1) : "";
    if (prefix.trim() || above.trim()) template = "\n" + template;
  }
  ta.setRangeText(template, slash.start, end, "end");
  const shift = template.length - (gen ? gen.text : item.template).length;
  if (gen?.select) {
    // Select by text, not by offset: a fence's own markers are hidden while it
    // is being edited, so offsets into the template do not survive.
    const i = ta.value.lastIndexOf(gen.select);
    if (i >= 0) ta.setSelectionRange(i, i + gen.select.length);
    else ta.setSelectionRange(ta.value.length, ta.value.length);
  } else if (gen) {
    const pos = slash.start + shift + gen.caret;
    ta.setSelectionRange(pos, pos);
  } else if (item.sel) {
    // Select the placeholder so typing replaces it, like a fresh Notion table.
    ta.setSelectionRange(slash.start + shift + item.sel[0], slash.start + shift + item.sel[1]);
  } else if (item.caret != null) {
    const pos = slash.start + shift + item.caret;
    ta.setSelectionRange(pos, pos);
  }
  ta.dispatchEvent(new Event("input", { bubbles: true }));
  closeSlash();
  item.after?.();
}

/* ------------------------------------------------------------- media blocks */

// Slash commands that need more than a text template hand the caret position to
// an action: the picker runs on the server, and the markdown line is written
// when it comes back. The `/image` text is removed straight away so a cancel
// doesn't leave it behind.
function insertTarget(start, end) {
  const ta = el.editor;
  const value = ta.value.slice(0, start) + ta.value.slice(end);
  ta.value = value;
  ta.setSelectionRange(start, start);
  commitBody(value, { rerender: true });
  return { pos: start, snapshot: value };
}

function caretTarget() {
  const ta = el.editor;
  return { pos: ta.selectionStart, snapshot: ta.value };
}

/** Insert a block on its own line(s) and leave the caret under it. */
function insertBlockAt(target, md) {
  const ta = el.editor;
  // The user may have typed while the picker was open; fall back to the caret.
  const pos = ta.value === target.snapshot ? target.pos : ta.selectionStart;
  const before = ta.value.slice(0, pos);
  const after = ta.value.slice(pos);
  const lead = before && !before.endsWith("\n") ? "\n" : "";
  const text = lead + md + "\n";
  ta.value = before + text + after;
  const caret = pos + text.length;
  ta.setSelectionRange(caret, caret);
  // commitBody re-renders and hands the caret back to the block editor.
  commitBody(ta.value, { rerender: true });
}

const safeAlt = (s) => String(s || "file").replace(/[[\]()]/g, "").trim() || "file";

// One syntax for every attachment: a markdown image link. The extension picks
// the renderer, and the path stays relative so the vault survives a move.
function mediaMarkdown(a) {
  const alt = safeAlt(a.name.replace(/\.[^.]+$/, ""));
  return `![${alt}](${encodeLocalPath(a.href)})`;
}

async function attachFile(kind, target = caretTarget()) {
  if (!state.page || state.page.type === "database") return;
  const page = state.page.path, epoch = state.pageEpoch, workspace = state.workspace;
  try {
    const res = await api("/api/attach", { method: "POST", body: { page, kind } });
    if (res.cancelled) return;
    if (state.workspaceSwitching || state.workspace !== workspace || !sameSession(epoch, page)) {
      toast("Attachment saved to the original workspace; not inserted into another page");
      return;
    }
    insertBlockAt(target, mediaMarkdown(res.attachment));
    toast(`Added ${res.attachment.name}`);
  } catch (err) {
    toast(err.message, "error");
  }
}

/** Ask for a URL in a small popover anchored at the caret. */
function askUrl(head, placeholder) {
  return new Promise((resolve) => {
    const coords = caretBox();
    const node = document.createElement("div");
    node.className = "url-pop";
    node.dataset.opensMenu = "1";
    node.innerHTML =
      `<div class="url-head">${escapeHtml(head)}</div>` +
      `<input class="url-input" placeholder="${escapeHtml(placeholder)}" spellcheck="false" />` +
      `<button class="btn primary url-add">Add</button>`;
    document.body.appendChild(node);
    const input = $(".url-input", node);
    const rect = node.getBoundingClientRect();
    node.style.left = clampLeft(coords.left, rect.width) + "px";
    node.style.top = clampTop(coords.top + coords.height + 6, rect.height) + "px";

    let done = false;
    const finish = (value) => {
      if (done) return;
      done = true;
      node.remove();
      resolve(value);
    };
    const submit = () => {
      const v = input.value.trim();
      if (!v) {
        input.focus();
        return;
      }
      finish(v);
    };
    $(".url-add", node).onclick = submit;
    input.addEventListener("keydown", (e) => {
      if (e.key === "Enter") {
        e.preventDefault();
        submit();
      } else if (e.key === "Escape") {
        e.preventDefault();
        finish("");
      }
      e.stopPropagation();
    });
    // Clicking the page abandons the prompt; the field keeps focus otherwise.
    setTimeout(() => input.focus(), 0);
    const away = (e) => {
      if (!node.contains(e.target)) {
        finish("");
        document.removeEventListener("mousedown", away, true);
      }
    };
    setTimeout(() => document.addEventListener("mousedown", away, true), 0);
  });
}

async function addBookmark(target = caretTarget()) {
  if (!state.page) return;
  const url = await askUrl("Paste a link", "https://…");
  if (!url) {
    markDirtyAndSave();
    return;
  }
  let title = url;
  try {
    const meta = await api("/api/bookmark", { method: "POST", body: { url } });
    title = meta.title || meta.site || url;
  } catch {
    /* offline is fine: the card just shows the host */
  }
  const href = /^https?:\/\//i.test(url) ? url : `https://${url}`;
  insertBlockAt(target, `[${safeAlt(title).replace(/\n/g, " ")}](${href})`);
}

// Dropping files from Finder onto a page uploads them into attachments/ and
// writes the markdown line.
async function dropFiles(files, target) {
  const page = state.page?.path, epoch = state.pageEpoch, workspace = state.workspace;
  const current = () => !state.workspaceSwitching && state.workspace === workspace && sameSession(epoch, page);
  if (!page || state.page.type === "database") return;
  for (const file of files) {
    if (!current()) break;
    const qs = new URLSearchParams({ name: file.name, page });
    try {
      const res = await fetch(`/api/upload?${qs}`, {
        method: "POST",
        headers: requestHeaders(),
        body: file,
      });
      const data = await res.json();
      if (!res.ok) throw new Error(data.message || "upload failed");
      if (!current()) {
        toast("Attachment saved to the original workspace; not inserted into another page");
        break;
      }
      insertBlockAt(target, mediaMarkdown(data.attachment));
      toast(`Added ${data.attachment.name}`);
    } catch (err) {
      toast(err.message, "error");
    }
  }
}

/* ------------------------------------------------------------------ export */

// The renderer normally points media at /files?…; an export has to carry its
// own bytes, so it hands the server vault-relative paths to inline instead.
function exportCtx(source) {
  return {
    wikiStatus: (t) => state.linkResolver.wiki(t).status,
    relativeStatus: (raw) => state.linkResolver.markdown(resolveRelative(source, raw)).status,
    fileUrl: (raw) => {
      const rel = resolveRelative(source, raw);
      return rel ? "collector-asset:" + encodeLocalPath(rel) : "";
    },
  };
}

async function exportPage(format, path = state.page?.path) {
  if (!path || state.workspaceSwitching) return;
  const workspace = state.workspace;
  // Markdown exports copy disk bytes. Never silently export a stale version
  // of the current note or accidentally export the selected note for another
  // tree row.
  let p;
  try {
    if (state.page?.path === path) {
      const epoch = state.pageEpoch;
      if (!(await flushPendingSave()) || !sameSession(epoch, path)) return;
      p = state.page;
    } else {
      p = (await api("/api/page?path=" + encodeURIComponent(path))).page;
    }
  } catch (err) {
    toast(err.message || "Export failed", "error");
    return;
  }
  if (!p || state.workspaceSwitching || state.workspace !== workspace) return;
  if (p.type === "database") {
    toast("Databases export as markdown only for now");
    if (format !== "md") return;
  }
  const title = p.title || baseName(p.path) || "Untitled";
  const payload = {
    path: p.path,
    title,
    format,
    icon: p.icon || "",
    tags: p.tags || [],
    created: p.created || 0,
    updated: p.updated || 0,
  };
  if (format !== "md") payload.html = renderMarkdown(p.body || "", exportCtx(p.path));
  try {
    const res = await api("/api/export", { method: "POST", body: payload });
    if (res.cancelled) return;
    toast(`Exported ${res.name}`);
  } catch (err) {
    toast(err.message || "Export failed");
  }
}

/* ------------------------------------------------------- code block header */

const CODE_LANGS = [
  ["text", "Plain text"],
  ["go", "Go"],
  ["js", "JavaScript"],
  ["ts", "TypeScript"],
  ["python", "Python"],
  ["bash", "Shell"],
  ["json", "JSON"],
  ["yaml", "YAML"],
  ["html", "HTML"],
  ["css", "CSS"],
  ["sql", "SQL"],
  ["rust", "Rust"],
  ["c", "C"],
  ["cpp", "C++"],
  ["java", "Java"],
  ["markdown", "Markdown"],
];

const FENCE_LINE = /^(\s*(?:```+|~~~+)\s*)[\w+#.-]*\s*$/;

// The language lives in the fence itself, so the block stays plain markdown.
function setCodeLang(line, lang) {
  const lines = (state.page?.body || "").split("\n");
  const m = (lines[line] || "").match(FENCE_LINE);
  if (!m) return;
  lines[line] = m[1] + (lang === "text" ? "" : lang);
  commitBody(lines.join("\n"));
  renderPreview();
}

function openCodeLangMenu(btn) {
  const line = Number(btn.closest(".md-code")?.dataset.line);
  if (!Number.isFinite(line)) return;
  const r = btn.getBoundingClientRect();
  openMenu(
    r.left,
    r.bottom + 4,
    CODE_LANGS.map(([key, label]) => ({ label, action: () => setCodeLang(line, key) }))
  );
}

async function copyCode(btn) {
  const code = btn.closest(".md-code")?.querySelector("code");
  if (!code) return;
  try {
    await navigator.clipboard.writeText(code.innerText);
    const label = btn.textContent;
    btn.textContent = "Copied";
    setTimeout(() => (btn.textContent = label), 1400);
  } catch {
    toast("Copy failed", "error");
  }
}

/** Open an attachment in whatever app the OS uses for it. */
async function openVaultFile(rel) {
  try {
    await api("/api/open-file", { method: "POST", body: { path: rel } });
  } catch (err) {
    toast(err.message, "error");
  }
}

/* ------------------------------------------------------- link-to-page UI */

// Popovers hang off a caret that may be scrolled out of view; keep them on
// screen either way.
function clampLeft(left, width) {
  return Math.max(12, Math.min(left, window.innerWidth - width - 16));
}

function clampTop(top, height) {
  return Math.max(12, Math.min(top, window.innerHeight - height - 12));
}


// Pages are fetched once per picker session and filtered in memory; 200 rows is
// nothing and it keeps typing instant.
let pageRefsCache = { at: 0, items: null, loading: null };

function resetPageRefsCache() {
  pageRefsCache = { at: 0, items: null, loading: null };
}

function pageRefs() {
  if (pageRefsCache.items && Date.now() - pageRefsCache.at < 20000) {
    return Promise.resolve(pageRefsCache.items);
  }
  if (!pageRefsCache.loading) {
    pageRefsCache.loading = api("/api/pages?limit=300")
      .then((res) => {
        pageRefsCache.items = res.pages || [];
        pageRefsCache.at = Date.now();
        return pageRefsCache.items;
      })
      .catch(() => [])
      .finally(() => {
        pageRefsCache.loading = null;
      });
  }
  return pageRefsCache.loading;
}

/** The text of an unclosed `[[link` before the caret, if any. */
function linkQueryFromInput() {
  const ta = el.editor;
  const caret = ta.selectionStart;
  if (caret !== ta.selectionEnd) return null;
  const m = ta.value.slice(0, caret).match(/\[\[([^\[\]\n]*)$/);
  if (!m) return null;
  return { start: caret - m[1].length - 2, query: m[1] };
}

function subseq(needle, hay) {
  let i = 0;
  for (const ch of hay) {
    if (ch === needle[i]) i++;
    if (i === needle.length) return true;
  }
  return needle.length === 0 ? false : i === needle.length;
}

function filterLinkItems(all, query) {
  const q = query.trim().toLowerCase();
  const self = state.page?.path;
  const pool = all.filter((p) => p.path !== self);
  if (!q) return pool.slice(0, 80);
  const head = [];
  const mid = [];
  const fuzzy = [];
  for (const p of pool) {
    const t = (p.title || "").toLowerCase();
    if (t.startsWith(q)) head.push(p);
    else if (t.includes(q)) mid.push(p);
    else if (subseq(q, t)) fuzzy.push(p);
  }
  return head.concat(mid, fuzzy).slice(0, 80);
}

/** Returns true when the picker is (or just was) driving the input. */
function updateLinkerFromInput() {
  const q = linkQueryFromInput();
  if (!q) {
    closeLinker();
    return false;
  }
  const known = pageRefsCache.items;
  linker.open = true;
  linker.start = q.start;
  linker.query = q.query;
  linker.sel = 0;
  linker.items = filterLinkItems(known || [], q.query);
  renderLinker();
  if (!known) {
    const seq = (linker.seq = (linker.seq || 0) + 1);
    pageRefs().then(() => {
      if (seq !== linker.seq || !linker.open) return;
      linker.items = filterLinkItems(pageRefsCache.items || [], linker.query);
      linker.sel = Math.min(linker.sel, Math.max(0, linker.items.length - 1));
      renderLinker();
    });
  }
  return true;
}

function renderLinker() {
  if (!linker.node) {
    linker.node = document.createElement("div");
    linker.node.className = "link-menu";
    document.body.appendChild(linker.node);
  }
  const rows = linker.items
    .map((p, i) => {
      const ic = `<span class="link-ic${p.icon && p.icon !== DB_ICON ? " emoji" : ""}">${pageGlyph(p.icon)}</span>`;
      const dir = p.dir ? `<span class="link-dir">${escapeHtml(p.dir)}</span>` : "";
      return `<button class="link-row ${i === linker.sel ? "sel" : ""}" data-idx="${i}">
        ${ic}<span class="link-title">${escapeHtml(p.title || baseName(p.path))}</span>${dir}
      </button>`;
    })
    .join("");
  linker.node.innerHTML = `<div class="link-head">Select a page</div>${rows || `<div class="link-empty">No pages match “${escapeHtml(linker.query)}”</div>`}`;
  const coords = caretBox();
  const rect = linker.node.getBoundingClientRect();
  let top = coords.top + coords.height + 6;
  if (top + rect.height > window.innerHeight - 12) top = coords.top - rect.height - 6;
  linker.node.style.left = clampLeft(coords.left, rect.width) + "px";
  linker.node.style.top = clampTop(top, rect.height) + "px";
  $$("button[data-idx]", linker.node).forEach((b) => {
    b.onmousedown = (e) => e.preventDefault();
    b.onclick = () => applyLinker(linker.items[Number(b.dataset.idx)]);
  });
  scrollLinkerIntoView();
}

function renderLinkerSelection() {
  if (!linker.node) return;
  $$("button[data-idx]", linker.node).forEach((b) => b.classList.toggle("sel", Number(b.dataset.idx) === linker.sel));
  scrollLinkerIntoView();
}

function scrollLinkerIntoView() {
  const on = linker.node?.querySelector(".link-row.sel");
  if (!on) return;
  const box = linker.node.getBoundingClientRect();
  const r = on.getBoundingClientRect();
  if (r.top < box.top + 28) linker.node.scrollTop -= box.top + 28 - r.top;
  else if (r.bottom > box.bottom - 4) linker.node.scrollTop += r.bottom - (box.bottom - 4);
}

function closeLinker() {
  linker.open = false;
  if (linker.node) {
    linker.node.remove();
    linker.node = null;
  }
}

function applyLinker(item) {
  if (!item) return;
  const ta = el.editor;
  const caret = ta.selectionStart;
  const end = Math.max(caret, linker.start);
  closeLinker();
  ta.focus();
  ta.setRangeText(state.linkResolver.linkFor(item.path, item.title || baseName(item.path)), linker.start, end, "end");
  ta.dispatchEvent(new Event("input", { bubbles: true }));
}

/* -------------------------------------------------------------- creation */

function currentDir() {
  if (state.page) return dirOf(state.page.path);
  return "";
}

async function createPage(title = "") {
  if (state.needsWorkspace) {
    await pickFolder();
    return;
  }
  if (state.db && state.page?.type === "database") {
    state.db._newRow?.();
    return;
  }
  if (!(await flushPendingSave())) return;
  try {
    const dir = currentDir();
    const res = await api("/api/page", { method: "POST", body: { dir, title, kind: "page" } });
    if (dir) state.expanded.add(dir);
    saveExpanded();
    await refreshTree();
    if (await openPage(res.page.path)) focusTitle(true);
  } catch (err) {
    toast(err.message, "error");
  }
}

async function createDatabase(title = "") {
  if (state.needsWorkspace) {
    await pickFolder();
    return;
  }
  if (!(await flushPendingSave())) return;
  try {
    const dir = currentDir();
    const res = await api("/api/page", { method: "POST", body: { dir, title, kind: "database" } });
    if (dir) state.expanded.add(dir);
    saveExpanded();
    await refreshTree();
    if (await openPage(res.page.path)) focusTitle(true);
  } catch (err) {
    toast(err.message, "error");
  }
}

async function createFolder() {
  if (state.needsWorkspace) {
    await pickFolder();
    return;
  }
  try {
    const res = await api("/api/page", { method: "POST", body: { dir: currentDir(), title: "", kind: "folder" } });
    await refreshTree();
    state.expanded.add(res.page.path);
    saveExpanded();
    renderTree();
    setTimeout(() => {
      const row = el.tree.querySelector(`.tree-row[data-path="${CSS.escape(res.page.path)}"]`);
      if (row) startRename(row, res.page.path, true);
    }, 30);
  } catch (err) {
    toast(err.message, "error");
  }
}

function focusTitle(selectAll = false) {
  el.title.focus();
  if (selectAll) {
    const range = document.createRange();
    range.selectNodeContents(el.title);
    const sel = window.getSelection();
    sel.removeAllRanges();
    sel.addRange(range);
  }
}

async function duplicatePage(path) {
  const wasCurrent = state.page?.path === path;
  if (!(await flushPendingSave())) return;
  if (wasCurrent && state.page) path = state.page.path;
  try {
    const data = await api("/api/page?path=" + encodeURIComponent(path));
    const title = data.page.title + " copy";
    const created = await api("/api/page", {
      method: "POST",
      body: { dir: dirOf(path), title, kind: "page" },
    });
    await api("/api/page", {
      method: "PUT",
      body: {
        path: created.page.path,
        title: created.page.title,
        icon: data.page.icon,
        tags: data.page.tags,
        body: data.page.body,
        expectMod: created.page.modTime,
        expectRevision: created.page.revision || "",
        requireExisting: true,
      },
    });
    await refreshTree();
    await openPage(created.page.path);
    toast("Duplicated");
  } catch (err) {
    toast(err.message, "error");
  }
}

async function deletePath(path, isDir) {
  const ok = await confirmDialog({
    title: isDir ? "Delete folder?" : "Move page to trash?",
    message: isDir
      ? `“${baseName(path)}” and everything inside will be moved to .collector/trash.`
      : `“${titleOf(path)}” will be moved to .collector/trash, so nothing is lost.`,
    confirm: "Delete",
    danger: true,
  });
  if (!ok) return;
  const wasCurrent = state.page?.path === path;
  if (!(await flushPendingSave())) return;
  if (wasCurrent && state.page) path = state.page.path;
  try {
    await api("/api/delete", { method: "POST", body: { path } });
    const deletingCurrent =
      state.page && (isDir ? state.page.path === path || state.page.path.startsWith(path + "/") : state.page.path === path);
    if (deletingCurrent) {
      replacePage(null);
    }
    await refreshTree();
    if (deletingCurrent) {
      const next = state.recentPages.find((p) => p.path !== path);
      if (next) openPage(next.path);
      else showEmpty();
    }
    toast("Moved to trash");
  } catch (err) {
    toast(err.message, "error");
  }
}

function startRename(row, path, isDir) {
  const label = row.querySelector(".row-label");
  if (!label) return;
  label.contentEditable = "true";
  label.textContent = isDir ? baseName(path) : titleOf(path);
  label.focus();
  const range = document.createRange();
  range.selectNodeContents(label);
  const sel = window.getSelection();
  sel.removeAllRanges();
  sel.addRange(range);
  let done = false;
  const finish = async (save) => {
    if (done) return;
    done = true;
    label.contentEditable = "false";
    const name = label.textContent.trim();
    if (!save || !name || name === (isDir ? baseName(path) : titleOf(path))) {
      renderTree();
      return;
    }
    const wasCurrent = state.page?.path === path;
    if (!(await flushPendingSave())) { renderTree(); return; }
    if (wasCurrent && state.page) path = state.page.path;
    try {
      await relocateInTree("/api/rename", {path,name});
      await refreshTree();
    } catch (err) {
      toast(err.message, "error");
      renderTree();
    }
  };
  label.onkeydown = (e) => {
    e.stopPropagation();
    if (e.key === "Enter") {
      e.preventDefault();
      label.blur();
    }
    if (e.key === "Escape") {
      e.preventDefault();
      finish(false);
    }
  };
  label.onblur = () => finish(true);
  label.onclick = (e) => e.stopPropagation();
}

/* ----------------------------------------------------------------- menus */

function closeMenu() {
  if (menu) {
    menu.remove();
    menu = null;
  }
}

function positionPopup(node, x, y) {
  document.body.appendChild(node);
  const rect = node.getBoundingClientRect();
  node.style.left = Math.max(8, Math.min(x, window.innerWidth - rect.width - 8)) + "px";
  node.style.top = Math.max(8, Math.min(y, window.innerHeight - rect.height - 8)) + "px";
  menu = node;
  return node;
}

function openMenu(x, y, items, { className = "popover", search = false } = {}) {
  closeMenu();
  const node = document.createElement("div");
  node.className = className;
  const actionable = [];
  node.innerHTML = items
    .map((it) => {
      if (it === "-") return '<div class="menu-sep"></div>';
      if (it.head) return `<div class="menu-head${it.path ? " path" : ""}">${escapeHtml(it.head)}</div>`;
      actionable.push(it);
      return `<button class="menu-item ${it.danger ? "danger" : ""}" ${it.disabled ? "disabled" : ""} data-key="${escapeHtml(
        it.key || ""
      )}">${it.icon ? icon(it.icon) : ""}<span>${escapeHtml(it.label)}</span>${
        it.hint ? `<span class="hint">${escapeHtml(it.hint)}</span>` : ""
      }</button>`;
    })
    .join("");
  let input = null;
  if (search) {
    input = document.createElement("input");
    input.className = "menu-search";
    input.placeholder = "Search actions…";
    input.spellcheck = false;
    input.addEventListener("input", () => {
      const q = input.value.trim().toLowerCase();
      $$(".menu-item", node).forEach((btn) => {
        btn.classList.toggle("off", Boolean(q) && !btn.textContent.toLowerCase().includes(q));
      });
      $$(".menu-sep", node).forEach((sep) => sep.classList.toggle("off", Boolean(q)));
    });
    input.addEventListener("keydown", (e) => {
      if (e.key === "Enter") {
        e.preventDefault();
        $$(".menu-item", node)
          .find((btn) => !btn.classList.contains("off"))
          ?.click();
      }
    });
    node.prepend(input);
  }
  positionPopup(node, x, y);
  $$(".menu-item", node).forEach((btn, i) => {
    btn.onclick = () => {
      closeMenu();
      actionable[i]?.action?.();
    };
  });
  if (input) setTimeout(() => input.focus(), 0);
  return node;
}

function openPageMenu(x, y, path, isDir = false) {
  if (!path) return;
  const items = [];
  if (isDir) {
    items.push(
      { label: "New page inside", icon: "plus", action: () => createPageIn(path) },
      { label: "New subfolder", icon: "folder-plus", action: () => createFolderIn(path) },
      "-",
      { label: "Rename", icon: "edit", action: () => renameInTree(path) },
      { label: "Reveal in Finder", icon: "folder-open", action: () => reveal(path) },
      "-",
      { label: "Delete folder", icon: "trash", danger: true, action: () => deletePath(path, true) }
    );
  } else {
    items.push(
      { label: "Rename", icon: "edit", action: () => renameInTree(path) },
      { label: "Duplicate", icon: "copy", action: () => duplicatePage(path) },
      { label: "Copy page link", icon: "link", action: () => copyLink(path) },
      "-",
      { label: "Open", icon: "file", action: () => openPage(path) },
      "-",
      { label: "Export as PDF…", icon: "download", action: () => exportPage("pdf", path) },
      { label: "Export as HTML…", icon: "download", action: () => exportPage("html", path) },
      { label: "Export as Markdown…", icon: "download", action: () => exportPage("md", path) },
      "-",
      { label: "Reveal in Finder", icon: "folder-open", action: () => reveal(path) },
      "-",
      { label: "Move to trash", icon: "trash", danger: true, action: () => deletePath(path, false) }
    );
  }
  if (!isDir && state.page?.path === path) {
    items.unshift({ label: "Undo page edit", hint: "⌘Z", disabled: !pageHistory.canUndo || state.conflict, action: () => applyPageHistory() },
      { label: "Redo page edit", hint: "⇧⌘Z", disabled: !pageHistory.canRedo || state.conflict, action: () => applyPageHistory(true) }, "-");
  }
  openMenu(x, y, items);
}

function openWorkspaceMenu(x, y) {
  openMenu(x, y, [
    { head: state.workspace || "No folder open", path: true },
    { label: "Open another folder…", icon: "folder-open", action: pickFolder },
    { label: "Reveal in Finder", icon: "external", action: () => reveal("") },
    { label: "Trash…", icon: "trash", action: openTrash },
    { label: "Link diagnostics…", icon: "link", action: openLinkDiagnostics },
    ...(state.pendingLinkPlans.size ? [{label: "Review link updates…",icon:"link",action:reviewLinkUpdates}] : []),
    "-",
    { label: state.theme === "dark" ? "Light mode" : "Dark mode", icon: state.theme === "dark" ? "sun" : "moon", action: toggleTheme },
    { label: "New page", icon: "plus", hint: "⌘N", action: () => createPage() },
    { label: "Search", icon: "search", hint: "⌘P", action: openPalette },
  ]);
}

async function openTrash() {
  if (!state.workspace) return;
  const workspace = state.workspace;
  let data;
  try {
    data = await api("/api/trash");
  } catch (err) {
    toast(err.message, "error");
    return;
  }
  if (state.workspace !== workspace || data.workspace !== workspace) return;
  const dialog = document.createElement("dialog");
  dialog.className = "trash-dialog palette";
  dialog.setAttribute("aria-labelledby", "trash-title");
  dialog.innerHTML = `<header class="trash-head">
    <div><h2 id="trash-title">Trash</h2>
    <p>Restore deleted pages and folders. Existing files are never replaced.</p></div>
    <button class="btn-ghost" data-close>Close</button>
  </header><div class="trash-list"></div><div class="trash-status" role="status" aria-live="polite"></div>`;
  document.body.appendChild(dialog);
  const list = $(".trash-list", dialog);
  const status = $(".trash-status", dialog);
  const close = $("[data-close]", dialog);
  let busy = false;
  close.onclick = () => dialog.close();
  dialog.addEventListener("cancel", (e) => { if (busy) e.preventDefault(); });
  dialog.addEventListener("close", () => dialog.remove(), { once: true });

  function render(entries) {
    list.replaceChildren();
    if (!entries.length) {
      const empty = document.createElement("p");
      empty.className = "palette-empty";
      empty.textContent = "Trash is empty.";
      list.append(empty);
    }
    for (const entry of entries) {
      const row = document.createElement("form");
      row.className = "trash-row";
      const glyph = document.createElement("span");
      glyph.className = "trash-icon";
      glyph.innerHTML = icon(entry.dir ? "folder" : "file");
      const detail = document.createElement("div");
      detail.className = "trash-detail";
      const name = document.createElement("div");
      name.className = "trash-path";
      name.textContent = entry.path;
      const stamp = document.createElement("div");
      stamp.className = "trash-time";
      stamp.textContent = new Date(entry.deletedAt).toLocaleString() + (entry.legacy ? " · older trash" : "");
      const choice = document.createElement("label");
      choice.className = "trash-choice";
      choice.hidden = true;
      choice.textContent = "Restore to another path";
      const input = document.createElement("input");
      input.type = "text";
      input.value = entry.path;
      input.disabled = true;
      input.required = true;
      choice.append(input);
      detail.append(name, stamp, choice);
      const button = document.createElement("button");
      button.className = "btn-primary";
      button.type = "submit";
      button.textContent = "Restore";
      button.setAttribute("aria-label", "Restore " + entry.path);
      row.append(glyph, detail, button);
      list.append(row);
      row.onsubmit = async (e) => {
        e.preventDefault();
        if (busy || state.workspace !== workspace) return;
        busy = true;
        close.disabled = true;
        button.disabled = true;
        status.textContent = "";
        try {
          if (!(await flushPendingSave()) || state.workspace !== workspace) {
            status.textContent = "Close Trash and resolve the pending edit before restoring.";
            return;
          }
          const result = await api("/api/trash/restore", {
            method: "POST",
            body: { id: entry.id, target: input.disabled ? "" : input.value, workspace },
          });
          status.textContent = result.indexWarning || "Restored " + result.entry.path;
          row.remove();
          if (state.workspace === workspace) {
            const parent = dirOf(result.entry.path);
            if (parent) {
              let path = parent;
              while (path) { state.expanded.add(path); path = dirOf(path); }
              saveExpanded();
            }
            await refreshTree();
            refreshCalendar();
            state.db?._refresh?.();
            const cur = state.page?.path;
            if (cur) {
              try {
                const current = await api("/api/page?path=" + encodeURIComponent(cur));
                if (state.workspace === workspace && state.page?.path === cur) {
                  state.backlinks = current.backlinks || [];
                  renderBacklinks();
                  if (!state.dirty && !state.conflict && !blocks?.isEditing?.()) renderPreview();
                }
              } catch { /* restored object is on disk; current page may have changed */ }
            }
            try {
              const fresh = await api("/api/trash");
              if (fresh.workspace === workspace) render(fresh.entries);
            } catch { /* leave successful restore visible */ }
          }
        } catch (err) {
          if ((err.status === 409 && err.code === "conflict") || err.status === 400) {
            choice.hidden = false;
            input.disabled = false;
            button.textContent = "Restore to new path";
            button.setAttribute("aria-label", "Restore to new path: " + entry.path);
            status.textContent = err.status === 409
              ? "That path is occupied. Choose another path; nothing has been replaced."
              : "Cannot restore using that path. Choose a valid path; nothing has been replaced.";
            input.focus();
            input.select();
          } else {
            status.textContent = err.message;
          }
        } finally {
          busy = false;
          close.disabled = false;
          button.disabled = false;
        }
      };
    }
  }
  render(data.entries);
  dialog.showModal();
  close.focus();
}

function renameInTree(path) {
  const row = el.tree.querySelector(`.tree-row[data-path="${CSS.escape(path)}"]`);
  if (row) startRename(row, path, row.dataset.dir === "1");
}

async function createPageIn(dir) {
  if (!(await flushPendingSave())) return;
  try {
    state.expanded.add(dir);
    saveExpanded();
    const res = await api("/api/page", { method: "POST", body: { dir, title: "", kind: "page" } });
    await refreshTree();
    if (await openPage(res.page.path)) focusTitle(true);
  } catch (err) {
    toast(err.message, "error");
  }
}

async function createFolderIn(dir) {
  try {
    const res = await api("/api/page", { method: "POST", body: { dir, title: "", kind: "folder" } });
    await refreshTree();
    state.expanded.add(dir);
    saveExpanded();
    renderTree();
    setTimeout(() => renameInTree(res.page.path), 30);
  } catch (err) {
    toast(err.message, "error");
  }
}

function reveal(path) {
  api("/api/reveal", { method: "POST", body: { path } }).catch((err) => toast(err.message, "error"));
}

async function copyLink(path) {
  const text = state.linkResolver.linkFor(path,titleOf(path));
  try {
    await navigator.clipboard.writeText(text);
    toast("Copied " + text);
  } catch {
    toast("Clipboard unavailable", "error");
  }
}

function openEmojiPicker(x, y) {
  const emojis =
    "📄 📝 📓 📔 📒 📚 📖 🔖 🗂 🗒 🗓 📅 ✅ ☑️ ⏳ ⏰ 🎯 🚀 ✨ 💡 🔥 ⭐️ 🌱 🌿 🍀 🌊 🏔 🌤 ☀️ 🌙 ⚡️ 🧠 💭 💬 🗣 📣 🔔 🔍 🔗 🧩 🧪 ⚗️ 🛠 ⚙️ 🧰 🖥 💻 ⌨️ 🖱 📱 🎧 🎨 🖌 📐 📏 ✏️ 🖊 🖋 🗑 📌 📍 🏷 💼 🏠 🏡 🏢 🗺 🧭 🚗 ✈️ 🎒 🧳 👤 👥 🐣 🐙 🦊 🐝 🌵 🍁 🍂 🌸 🌻 🍎 🍋 🍵 ☕️ 🍰 🎉 🎁 🏆 🥇 🧘".split(
      " "
    );
  closeMenu();
  const node = document.createElement("div");
  node.className = "popover";
  node.style.padding = "4px";
  node.innerHTML =
    `<div class="emoji-grid">${emojis
      .map((e) => `<button data-emoji="${escapeHtml(e)}">${e}</button>`)
      .join("")}</div><div class="menu-sep"></div><button class="menu-item" data-emoji="">${icon(
      "x"
    )}<span>Remove icon</span></button>`;
  positionPopup(node, x, y);
  $$("[data-emoji]", node).forEach((b) => {
    b.onclick = () => {
      if (!state.page) return;
      state.page.icon = b.dataset.emoji;
      scheduleSave();
      if (b.dataset.emoji) state.icons[state.page.path] = b.dataset.emoji;
      else delete state.icons[state.page.path];
      closeMenu();
      renderPage();
      renderTree();
      savePage();
    };
  });
}

/* --------------------------------------------------------------- palette */

// Search snippets come straight from the markdown source. Strip the syntax so
// results read like prose, while keeping the \x01/\x02 highlight markers.
function tidySnippet(raw) {
  return String(raw)
    .split(/([\u0001\u0002])/)
    .map((part) => {
      if (part === "\u0001" || part === "\u0002") return part;
      return part
        .replace(/^#{1,6}\s+/gm, "")
        .replace(/^>\s?/gm, "")
        .replace(/^\[!\w+\]\s*/gm, "")
        .replace(/^-\s+\[[ xX]\]\s+/gm, "")
        .replace(/^[-*+]\s+/gm, "")
        .replace(/^(?:-{3,}|\|[-: |]+\|)$/gm, "")
        .replace(/[*_`~]{1,3}([^*_`~]+)[*_`~]{1,3}/g, "$1")
        .replace(/!\[([^\]]*)\]\([^)]*\)/g, "$1")
        .replace(/\[([^\]]*)\]\([^)]*\)/g, "$1")
        .replace(/\[\[([^\]|]*)(?:\|([^\]]*))?\]\]/g, (m, a, b) => b || a)
        .replace(/\s+/g, " ");
    })
    .join("")
    .trim();
}

function openPalette() {
  if (overlay) return;
  closeSlash();
  const scrim = document.createElement("div");
  scrim.className = "scrim";
  scrim.innerHTML = `
    <div class="palette" role="dialog" aria-label="Search">
      <div class="palette-input">
        ${icon("search")}
        <input id="palette-input" placeholder="Search pages, or type to create…" spellcheck="false" autocomplete="off" />
        <button class="icon-btn" id="palette-close" aria-label="Close">${icon("x")}</button>
      </div>
      <div class="palette-results" id="palette-results"></div>
      <div class="palette-foot"><span><kbd>↑</kbd><kbd>↓</kbd> navigate</span><span><kbd>↵</kbd> open</span><span><kbd>esc</kbd> close</span></div>
    </div>`;
  document.body.appendChild(scrim);
  overlay = scrim;
  const input = $("#palette-input", scrim);
  input.focus();
  scrim.addEventListener("mousedown", (e) => {
    if (e.target === scrim) closePalette();
  });
  $("#palette-close", scrim).onclick = closePalette;
  input.addEventListener("input", () => {
    clearTimeout(paletteTimer);
    paletteTimer = setTimeout(() => updatePalette(input.value), 80);
  });
  input.addEventListener("keydown", (e) => {
    if (e.key === "Escape") {
      e.preventDefault();
      closePalette();
    } else if (e.key === "ArrowDown") {
      e.preventDefault();
      paletteSel = (paletteSel + 1) % Math.max(1, paletteItems.length);
      paintPalette();
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      paletteSel = (paletteSel - 1 + Math.max(1, paletteItems.length)) % Math.max(1, paletteItems.length);
      paintPalette();
    } else if (e.key === "Enter") {
      e.preventDefault();
      const item = paletteItems[paletteSel];
      if (item) {
        closePalette();
        item.run();
      }
    }
  });
  updatePalette("");
}

let paletteTimer = 0;
let paletteItems = [];
let paletteSel = 0;

function closePalette() {
  if (overlay) {
    overlay.remove();
    overlay = null;
  }
  paletteItems = [];
}

function paletteCommands() {
  return [
    { group: "Actions", title: "New page", icon: "＋", hint: "⌘N", run: () => createPage() },
    { group: "Actions", title: "New database", icon: "▦", run: () => createDatabase() },
    { group: "Actions", title: "New folder", icon: "🗂", run: () => createFolder() },
    { group: "Actions", title: "Calendar", icon: "🗓", hint: "Events across the vault", run: () => toggleCalendar(true) },
    { group: "Actions", title: "Open another folder…", icon: "📂", run: pickFolder },
    {
      group: "Actions",
      title: state.theme === "dark" ? "Switch to light mode" : "Switch to dark mode",
      icon: state.theme === "dark" ? "☀️" : "🌙",
      run: toggleTheme,
    },
    { group: "Actions", title: "Export page as PDF…", icon: "🖨", run: () => exportPage("pdf") },
    { group: "Actions", title: "Export page as HTML…", icon: "🌐", run: () => exportPage("html") },
    { group: "Actions", title: "Export page as Markdown…", icon: "⬇️", run: () => exportPage("md") },
    { group: "Actions", title: "Reveal workspace in Finder", icon: "🧭", run: () => reveal("") },
  ];
}

function updatePalette(query) {
  const q = query.trim();
  const results = $("#palette-results");
  if (!results) return;
  if (!q) {
    const recents = state.recentPages.map((p) => ({
      group: "Recently edited",
      title: p.title,
      sub: p.dir || "workspace",
      icon: p.icon,
      meta: fmtTime(p.updated),
      run: () => {
        closePalette();
        openPage(p.path);
      },
    }));
    paletteItems = [...paletteCommands(), ...recents];
    paletteSel = 0;
    paintPalette();
    return;
  }
  api("/api/search?q=" + encodeURIComponent(q) + "&limit=30")
    .then((data) => {
      if (!overlay) return;
      const hits = (data.results || []).map((h) => ({
        group: "Pages",
        title: h.title,
        sub: h.dir || "workspace",
        icon: h.icon,
        snippet: tidySnippet(h.snippet || ""),
        run: () => {
          closePalette();
          openPage(h.path);
        },
      }));
      // Matches first: Enter should open what the user was looking for, not
      // create a new page that happens to share the query.
      paletteItems = [
        ...hits,
        {
          group: "Create",
          title: `New page “${q}”`,
          sub: "in " + (currentDir() || "workspace"),
          icon: "＋",
          run: () => createPage(q),
        },
      ];
      paletteSel = 0;
      paintPalette();
    })
    .catch(() => {});
}

function paintPalette() {
  const box = $("#palette-results");
  if (!box) return;
  if (!paletteItems.length) {
    box.innerHTML = `<div class="palette-empty">No results</div>`;
    return;
  }
  let lastGroup = "";
  let i = 0;
  const html = [];
  for (const item of paletteItems) {
    if (item.group !== lastGroup) {
      html.push(`<div class="palette-group">${escapeHtml(item.group)}</div>`);
      lastGroup = item.group;
    }
    const snippet = item.snippet
      ? `<div class="p-sub">${escapeHtml(tidySnippet(item.snippet))
          .replace(/\u0001/g, "<mark>")
          .replace(/\u0002/g, "</mark>")}</div>`
      : `<div class="p-sub">${escapeHtml(item.sub || "")}</div>`;
    html.push(
      `<button class="palette-item ${i === paletteSel ? "sel" : ""}" data-i="${i}">
        <span class="p-icon">${pageGlyph(item.icon)}</span>
        <span class="p-main"><div class="p-title">${escapeHtml(item.title)}</div>${snippet}</span>
        ${item.hint ? `<span class="hint">${escapeHtml(item.hint)}</span>` : ""}
      </button>`
    );
    i++;
  }
  box.innerHTML = html.join("");
  $$(".palette-item", box).forEach((b) => {
    const idx = Number(b.dataset.i);
    b.onmouseenter = () => {
      paletteSel = idx;
      $$(".palette-item", box).forEach((x) => x.classList.toggle("sel", Number(x.dataset.i) === idx));
    };
    b.onclick = () => {
      const item = paletteItems[idx];
      if (item) {
        closePalette();
        item.run();
      }
    };
  });
  const sel = box.querySelector(".palette-item.sel");
  sel?.scrollIntoView({ block: "nearest" });
}

/* ------------------------------------------------------------------ misc */

function confirmDialog({ title, message, confirm = "OK", danger = false }) {
  return new Promise((resolve) => {
    const scrim = document.createElement("div");
    scrim.className = "scrim";
    scrim.style.paddingTop = "24vh";
    scrim.innerHTML = `
      <div class="palette" style="width:min(420px,92vw)">
        <div style="padding:20px 22px 6px">
          <div style="font-size:16px;font-weight:600;letter-spacing:-0.01em">${escapeHtml(title)}</div>
          <div style="margin-top:7px;color:var(--text-soft);font-size:13px;line-height:1.55">${escapeHtml(message)}</div>
        </div>
        <div style="display:flex;justify-content:flex-end;gap:8px;padding:16px 18px">
          <button class="btn-ghost" data-act="cancel">Cancel</button>
          <button class="btn-primary" data-act="ok" style="${danger ? "background:#eb5757;color:#fff" : ""}">${escapeHtml(
            confirm
          )}</button>
        </div>
      </div>`;
    document.body.appendChild(scrim);
    const done = (v) => {
      scrim.remove();
      document.removeEventListener("keydown", onKey, true);
      resolve(v);
    };
    const onKey = (e) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        done(false);
      }
    };
    document.addEventListener("keydown", onKey, true);
    scrim.querySelector('[data-act="cancel"]').onclick = () => done(false);
    scrim.querySelector('[data-act="ok"]').onclick = () => done(true);
    scrim.addEventListener("mousedown", (e) => {
      if (e.target === scrim) done(false);
    });
    scrim.querySelector('[data-act="ok"]').focus();
  });
}

function bindShortcuts() {
  document.addEventListener("keydown", (e) => {
    const mod = e.metaKey || e.ctrlKey;
    if (mod && e.key.toLowerCase() === "p") {
      e.preventDefault();
      if (overlay) closePalette();
      else openPalette();
      return;
    }
    if (mod && e.key.toLowerCase() === "n") {
      e.preventDefault();
      createPage();
      return;
    }
    if (mod && e.key === "\\") {
      e.preventDefault();
      setSidebar(document.body.classList.contains("sidebar-hidden"));
      return;
    }
    if (mod && e.key.toLowerCase() === "s") {
      e.preventDefault();
      finishActiveCell();
      if (state.page && (state.dirty || state.saving)) savePage();
      else if (!state.conflict && !state.workspaceStale && !state.externalPending) updateSaveState("saved");
      return;
    }
    if (e.key === "Escape") {
      if (overlay) closePalette();
      closeMenu();
      closeSlash();
    }
  });
}

function connectEvents() {
  try {
    const es = new EventSource("/api/events?t=" + encodeURIComponent(TOKEN));
    es.onmessage = (ev) => {
      let data;
      try {
        data = JSON.parse(ev.data);
      } catch {
        return;
      }
      if (data.origin === CLIENT) return;
      if (data.type === "resync") { resyncWindow(); return; }
      if (data.type === "workspace") {
        if (state.workspace && data.workspace !== state.workspace && !state.workspaceSwitching) showWorkspaceChanged();
        return;
      }
      if (data.workspace && data.workspace !== state.workspace) return;
      if (data.type === "fs") onExternalChange(data.paths || [], data.subtrees || []);
      else if (data.type === "touch") onTouched(data.paths || []);
    };
    let connected = false;
    es.onopen = () => {
      if (connected) resyncWindow();
      connected = true;
    };
    es.onerror = () => {
      /* EventSource reconnects on its own */
    };
  } catch {
    /* ignore */
  }
}

async function resyncWindow() {
  if (!state.workspace || state.workspaceSwitching || state.workspaceStale) return;
  const workspace=state.workspace;
  try {
    const data=await api("/api/bootstrap");
    if (state.workspace!==workspace || state.workspaceSwitching) return;
    if (data.workspace!==workspace) {showWorkspaceChanged();return;}
    refreshTree();
    refreshCalendar();
    if (state.page) {
      state.externalPending=true;
      ++state.externalRevision;
      checkObservedPage();
    }
  } catch { /* the next reconnect or guarded save retries */ }
}

let treeRefreshTimer = 0;
let dbRefreshTimer = 0;
let touchRefreshTimer = 0;

/**
 * A touch is a file rewritten with the bytes it already had: a sync client
 * re-materialising it, an editor saving a document nobody edited. The page did
 * not change, so nothing is re-rendered and no caret moves — but the file's
 * stamp did move, and our next save is checked against that stamp. Take the new
 * one, so a sync in the background cannot turn into a conflict on the person
 * who is typing.
 */
function onTouched(paths) {
  const cur = state.page?.path;
  const epoch = state.pageEpoch;
  if (!cur || !paths.includes(cur) || state.conflict) return;
  clearTimeout(touchRefreshTimer);
  touchRefreshTimer = setTimeout(async () => {
    try {
      const data = await api("/api/page?path=" + encodeURIComponent(cur));
      if (!sameSession(epoch, cur) || state.conflict || state.saving || state.viewPromise) return;
      if (state.page.revision
        ? state.page.revision !== data.page.revision
        : !sameFields(editableFields(data.page), state.savedFields)) {
        showConflict();
        return;
      }
      state.page.revision = data.page.revision;
      state.page.modTime = data.page.modTime;
      state.page.size = data.page.size;
    } catch {
      /* the next save will say what happened */
    }
  }, 60);
}
// A stale browser tab must not silently adopt another tab's workspace.
function showWorkspaceChanged() {
  if (!state.workspace) return;
  state.workspaceStale = true;
  clearTimeout(state.saveTimer);
  updateSaveState("workspace");
  el.banner.classList.remove("hidden");
  el.banner.innerHTML = `<span>Another window changed the workspace. Your edits are still here.</span><span class="spacer"></span>
    <button data-act="reopen">Reopen original workspace</button>`;
  el.banner.querySelector('[data-act="reopen"]').onclick = async () => {
    const workspace = state.workspace;
    try {
      const data = await api("/api/workspace", {method:"POST", body:{path:workspace}});
      if (state.workspace !== workspace || data.workspace !== workspace) return;
      onWorkspaceData(data);
      renderTree();
      if (state.page) {
        state.externalPending = true;
        ++state.externalRevision;
        await checkObservedPage();
        if (state.workspaceStale || state.conflict) return;
      }
      hideBanner();
      if (state.dirty) await savePage();
      else updateSaveState("");
    } catch (err) { toast(err.message,"error"); }
  };
}

function exactAcknowledgement(data) {
  return state.page?.revision
    ? state.page.revision === data.page.revision
    : sameFields(editableFields(data.page), state.savedFields);
}

// Called by the save queue after acknowledging a write, before claiming
// Saved, if a different writer notified us while that request was in flight.
async function verifyAcknowledgedPage(epoch, path) {
  for (;;) {
    const observed = state.externalRevision;
    try {
      const data = await api("/api/page?path=" + encodeURIComponent(path));
      if (!sameSession(epoch,path) || state.workspaceStale) return false;
      if (!exactAcknowledgement(data)) { showConflict(); return false; }
      state.page.modTime = data.page.modTime;
      state.page.size = data.page.size;
      if (observed === state.externalRevision) {
        state.externalPending = false;
        return true;
      }
    } catch (err) {
      if (!sameSession(epoch,path)) return false;
      if (err instanceof ApiError && err.code === "workspace_changed") showWorkspaceChanged();
      else showConflict();
      return false;
    }
  }
}

async function checkObservedPage() {
  const path = state.page?.path, epoch = state.pageEpoch;
  if (!path || state.workspaceStale || state.saving || state.viewPromise || state.relocationPromise) return;
  const observed = state.externalRevision, edit = state.editRevision;
  try {
    const data = await api("/api/page?path=" + encodeURIComponent(path));
    if (!sameSession(epoch,path) || state.workspaceStale || state.saving || state.viewPromise) return;
    if (observed !== state.externalRevision || edit !== state.editRevision) {
      return checkObservedPage();
    }
    state.externalPending = false;
    if (exactAcknowledgement(data)) {
      // Duplicate own-write notification or identical sync touch: never
      // rerender or disturb a newer dirty body/caret.
      state.page.modTime = data.page.modTime;
      state.page.size = data.page.size;
      if (state.conflict) showConflict();
      return;
    }
    if (state.dirty || state.conflict || blocks?.isEditing?.() || $(".cell-editing")) {
      showConflict();
      return;
    }
    const keepScroll = el.scroller.scrollTop;
    replacePage(data.page, data.backlinks || []);
    renderPage();
    el.scroller.scrollTop = keepScroll;
    updateSaveState("");
    toast("Reloaded from disk");
  } catch (err) {
    if (!sameSession(epoch,path)) return;
    if (err instanceof ApiError && err.code === "workspace_changed") showWorkspaceChanged();
    else showConflict(); // missing/unreadable original; keep the displayed text
  }
}

function onExternalChange(paths, subtrees = []) {
  if (!state.workspace || state.workspaceStale) return;
  refreshCalendar();
  clearTimeout(treeRefreshTimer);
  treeRefreshTimer = setTimeout(() => refreshTree(), 120);
  if (state.db && state.page?.type === "database") {
    const src = state.db.source ? state.db.source + "/" : "";
    if (!src || paths.some((p) => p === state.page.path || p.startsWith(src)) ||
        subtrees.some(p=>src.startsWith(p+"/"))) {
      clearTimeout(dbRefreshTimer);
      dbRefreshTimer = setTimeout(() => state.db?._refresh?.(), 180);
    }
  }
  const cur = state.page?.path;
  if (!cur || (!paths.includes(cur) && !subtrees.some(p=>cur.startsWith(p+"/")))) return;
  state.externalPending = true;
  ++state.externalRevision;
  checkObservedPage();
}

/* --------------------------------------------------------------- calendar */

/** Bring a source line into view and let it glow for a moment. */
function revealLine(line) {
  const node =
    [...el.preview.children].find(
      (n) => n.dataset.end != null && Number(n.dataset.line) <= line && line < Number(n.dataset.end)
    ) || el.preview;
  node.scrollIntoView({ block: "center" });
  node.classList.remove("flash");
  void node.offsetWidth; // restart the animation
  node.classList.add("flash");
  setTimeout(() => node.classList.remove("flash"), 1500);
}

/**
 * Write an event by writing a block. The panel asks; the page is the answer:
 * one event, one ```events fence, added where the page ends.
 */
async function addEventOn(date, start = "", end = "") {
  if (state.needsWorkspace) return;
  if (!state.page) {
    // Nowhere to write yet: an events page is the natural home, and one is
    // only made when the vault has none.
    try {
      const hit = await api("/api/resolve?target=" + encodeURIComponent("Calendar")).catch(() => null);
      if (hit?.found && hit.path) {
        await openPage(hit.path);
      } else {
        const res = await api("/api/page", { method: "POST", body: { dir: "", title: "Calendar", kind: "page" } });
        await refreshTree();
        await openPage(res.page.path);
      }
    } catch (err) {
      toast(err.message, "error");
      return;
    }
  }
  if (!state.page || state.page.type === "database") {
    toast("Open a page to hold the event", "error");
    return;
  }
  if (!(await flushPendingSave())) return;

  const lines = (state.page.body || "").replace(/\r/g, "").split("\n");
  if (lines.length === 1 && !lines[0].trim()) lines.length = 0;
  const line = [date, [start, end].filter(Boolean).join("-"), PLACEHOLDER].filter(Boolean).join(" ");
  const at = insertBlock(lines, line);

  commitBody(lines.join("\n") + "\n", { rerender: true });
  await savePage();
  // The description is selected, so typing names the event.
  setTimeout(() => editTitle(at, { select: true }), 60);
}

/** The calendar's plus: a date and an optional time before it writes anything. */
async function addEventDialog(date) {
  const r = document.querySelector("#calendar-add")?.getBoundingClientRect();
  const pick = await askEvent({ date, head: "New event", x: (r?.right ?? window.innerWidth) - 258, y: r?.bottom ?? 90 });

  if (!pick) return;
  await addEventOn(pick.date, pick.start, pick.end);
}

/* ----------------------------------------------------------------- boot */

function initSidebarState() {
  const hidden = localStorage.getItem("collector-sidebar") === "0" || localStorage.getItem("not1-sidebar") === "0";
  setSidebar(!hidden);
}

// Handy for debugging from the devtools console.
window.collector = { state, openPage, refreshTree, savePage, blocks: () => blocks };

document.addEventListener("DOMContentLoaded", () => {
  initSidebarState();
  init();
});
