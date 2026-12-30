import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
const url = code => "data:text/javascript;base64," + Buffer.from(code).toString("base64");
const linkModule = url(await readFile(new URL("../web/links.js", import.meta.url), "utf8"));
const { LinkResolver, resolveRelative, inlineLinks } = await import(linkModule);
const renderer = (await readFile(new URL("../web/markdown.js", import.meta.url), "utf8")).replace('"./links.js"', JSON.stringify(linkModule));
const { renderMarkdown } = await import(url(renderer));

const resolver = new LinkResolver([
  {path:"Dup.md",title:"Dup"}, {path:"A/Dup.md",title:"Dup"},
  {path:"A/Café Notes.md",title:"Café Notes"}, {path:"A/Note.md",title:"Note"},
  {path:"A/Note.md.md",title:"Note.md"}
]);
assert.equal(resolver.wiki("Dup").status, "ambiguous");
assert.equal(resolver.wiki("Wrong/Dup").status, "missing");
assert.equal(resolver.wiki("./Dup.md").path, "Dup.md");
assert.equal(resolver.wiki("A/Dup").path, "A/Dup.md");
assert.equal(resolver.wiki("A/Note.md").path, "A/Note.md");
assert.equal(resolver.wiki("CAFÉ NOTES").path,"A/Café Notes.md");
assert.equal(resolver.linkFor("A/Dup.md","Dup"),"[[A/Dup.md|Dup]]");
assert.equal(resolver.linkFor("Dup.md","Dup"),"[[./Dup.md|Dup]]");
for (const [raw,want] of [
  ["../A/Caf%C3%A9%20Notes.md#heading", "A/Café Notes.md"],
  ["../A/Café\\ Notes.md","A/Café Notes.md"],
  ["../assets/a%2520b.pdf","assets/a%20b.pdf"],
  ["../assets/100%.pdf","assets/100%.pdf"],
  ["../assets/a%23b.pdf","assets/a#b.pdf"],
  ["../assets/a\\#b.pdf","assets/a#b.pdf"],
  ["%2e%2e/%2e%2e/outside.md",null],
  ["../.collector/index.db",null],
  ["%2Foutside.md",null],
  ["../%ff",null],
  ["../%00",null],
  ["../%0a",null],
]) assert.equal(resolveRelative("Notes/Home.md", raw), want, raw);
const refs=inlineLinks("[[Dup#part|alias]] [angle](<../A/Café Notes.md>) [escaped](../A/Café\\ Notes.md) `[[code]]`");
assert.deepEqual(refs.map(r=>r.target),["Dup","../A/Café Notes.md","../A/Café\\ Notes.md"]);
const ctx={
  wikiStatus:t=>resolver.wiki(t).status,
  relativeStatus:t=>resolver.markdown(resolveRelative("Notes/Home.md",t)).status,
  fileUrl:t=>resolveRelative("Notes/Home.md",t)||""
};
const html=renderMarkdown("[[Dup]] [[Wrong/Dup]] [[A&B]] [encoded](../A/Caf%C3%A9%20Notes.md#x) [miss](../wrong.md)\n\n![asset](../assets/a%2520b.pdf)\n\n![invalid](../../outside.png)",ctx);
assert.match(html,/class="wikilink ambiguous" data-wiki="Dup"/);
assert.match(html,/class="wikilink missing" data-wiki="Wrong\/Dup"/);
assert.match(html,/data-wiki="A&amp;B"/);
assert.match(html,/data-md="\.\.\/A\/Caf%C3%A9%20Notes.md#x"/);
assert.match(html,/class="internal-link missing"/);
assert.match(html,/href="assets\/a%20b.pdf"/);
assert.match(html,/class="missing-attachment"/);
assert.doesNotMatch(html,/src="\.\.\/\.\.\/outside\.png"/);
console.log("PASS wiki candidates, qualified links, percent/Unicode relative paths, escaping and Markdown rendering");

const { encodeLocalPath } = await import(linkModule);
for (const [tag,extensions] of [
  ["img", "png jpg jpeg gif webp bmp svg avif heic tiff"],
  ["video", "mp4 webm mov m4v mkv ogv"],
  ["audio", "mp3 wav m4a ogg oga flac aac opus"],
  ["a", "pdf zip txt"],
]) for (const ext of extensions.split(" ")) {
  const path = "assets/Deep/Café a%20 &(x)#." + ext;
  const target = "../" + encodeLocalPath(path);
  assert.equal(resolveRelative("Notes/Home.md",target),path);
  const markup = renderMarkdown("![attachment]("+target+")",ctx);
  assert.match(markup,new RegExp("<"+tag+"\\b"),markup);
}
console.log("PASS all supported attachment renderer extensions and percent/Unicode/fragment/parenthesis round trips");
