// Keeps the page up to date: reads it again every 5 seconds and changes only
// the nodes that differ, so scroll position, focus and selected text stay.
const main = document.querySelector("main");
const notice = document.getElementById("notice");
let busy = false;

// Nodes that can come and go, such as rows, have a data-key and are found by it.
// Other nodes match only the one in the same place, if it has the same tag.
// shortcut: a paragraph added in the middle of a body replaces what follows it,
// and a selection there is lost; compare the lists of nodes if bodies change often.
const key = (node) => node.dataset?.key ?? node.nodeName;

function patch(old, next) {
  if (old.isEqualNode(next)) return;
  if (old.nodeType !== Node.ELEMENT_NODE) {
    old.nodeValue = next.nodeValue;
    return;
  }
  for (const { name } of [...old.attributes]) if (!next.hasAttribute(name)) old.removeAttribute(name);
  for (const { name, value } of next.attributes) if (old.getAttribute(name) !== value) old.setAttribute(name, value);

  let at = old.firstChild;
  for (const child of [...next.childNodes]) {
    let match = at;
    if (child.dataset?.key) while (match && key(match) !== key(child)) match = match.nextSibling;
    if (!match || key(match) !== key(child)) {
      old.insertBefore(child, at);
      continue;
    }
    while (at !== match) {
      const gone = at;
      at = at.nextSibling;
      gone.remove();
    }
    patch(match, child);
    at = match.nextSibling;
  }
  while (at) {
    const gone = at;
    at = at.nextSibling;
    gone.remove();
  }
}

// The notice is a live region: write to it only when the text changes.
function say(text) {
  if (notice.textContent !== text) notice.textContent = text;
}

async function refresh() {
  if (document.hidden || busy) return;
  busy = true;
  try {
    const response = await fetch(location.href, { signal: AbortSignal.timeout(10000) });
    const page = new DOMParser().parseFromString(await response.text(), "text/html");
    const next = page.querySelector("main");
    if (response.status >= 500 || !next) {
      say("Not up to date: shortribs cannot read the tickets. Trying again.");
      return;
    }
    // A 404 is shown: the Board was deleted.
    patch(main, next);
    if (document.title !== page.title) document.title = page.title;
    say("");
  } catch {
    say("Not up to date: shortribs web is not running. Start it again to go on.");
  } finally {
    busy = false;
  }
}

setInterval(refresh, 5000);
document.addEventListener("visibilitychange", refresh);
