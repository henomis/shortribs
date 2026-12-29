// A small shortribs board that runs on the page: two agents claim and close
// the tickets of a feature, and the visitor can take some, stop an agent and
// release what it held. The rules and the output are those of the real thing.
(() => {
  const root = document.getElementById("board");
  if (!root) return;

  const board = "login-page";
  // The blockers are positions in this list, counted from 1.
  const plan = [
    { title: "Add session store", by: [], beats: 7, note: "store.go, done in 4be1f02" },
    { title: "Build the login form", by: [], beats: 11, note: "form.go, done in 91c7d3a" },
    { title: "Write the help page", by: [], beats: 9, note: "help.md, done in c02e6b8" },
    { title: "Wire form to sessions", by: [1, 2], beats: 9, note: "login.go, done in 5a90e7d" },
    { title: "Send the reset email", by: [1], beats: 8, note: "reset.go, done in e3f8812" },
    { title: "Test the login flow", by: [4, 5], beats: 8, note: "all tests pass, 77d0b1c" },
  ];
  const agents = [
    { name: "impl-1", stopped: false, left: 0 },
    { name: "impl-2", stopped: false, left: 0 },
    { name: "you", human: true },
  ];
  const calm = matchMedia("(prefers-reduced-motion: reduce)");

  let base = 0; // ids are never reused, so each board starts after the last one
  let tickets = [];
  let paused = calm.matches;

  const $ = (selector) => root.querySelector(selector);
  const make = (tag, cls, text = "") => {
    const el = document.createElement(tag);
    el.className = cls;
    el.textContent = text;
    return el;
  };
  const said = document.getElementById("board-said");

  const isOpen = (id) => tickets.some((t) => t.id === id && !t.closed);
  const state = (t) => t.closed ? "closed" : t.claim ? "claimed" : t.by.some(isOpen) ? "blocked" : "ready";
  const held = (agent) => tickets.find((t) => t.claim === agent.name && !t.closed);
  const line = (t) => `${t.id} [${state(t)}${state(t) === "claimed" ? " by " + t.claim : ""}] ${t.title}` +
    (t.by.length ? ` (blockers: ${t.by.join(" ")})` : "");
  const counts = () => ["ready", "blocked", "claimed", "closed"]
    .map((s) => `${tickets.filter((t) => state(t) === s).length} ${s}`).join(", ");

  function print(command, output, byVisitor) {
    $(".log").textContent = `$ shortribs ${command}\n${output}`;
    if (byVisitor) said.textContent = output;
  }

  function claim(agent, t) {
    const command = `ticket claim ${agent.human ? t.id : "--board " + board} --agent ${agent.name}`;
    const other = held(agent);
    if (other) {
      print(command, `shortribs: agent "${agent.name}" already holds ticket ${other.id} on board "${board}": close or release it first`, agent.human);
      return;
    }
    t.claim = agent.name;
    agent.left = t.beats;
    print(command, `counts: ${counts()}\n${line(t)}\nboard: ${board}`, agent.human);
  }

  function close(agent, t) {
    const waiting = tickets.filter((o) => state(o) === "blocked");
    t.closed = true;
    const ready = waiting.filter((o) => state(o) === "ready");
    print(`ticket close ${t.id} --agent ${agent.name} --resolution "${t.note}"`,
      `${line(t)}\nnow ready:\n${ready.map(line).join("\n") || "no tickets"}`, agent.human);
    spike(t);
  }

  function release(t) {
    t.claim = "";
    print(`ticket release ${t.id}`, line(t), true);
  }

  // The closed ticket goes from the rail to the spike.
  function spike(t) {
    const from = t.el.getBoundingClientRect();
    const focused = t.el.contains(document.activeElement);
    const slip = make("li", "slip");
    slip.append(make("span", "no", t.id), t.title);
    $(".spike ol").append(slip);
    if (focused) root.focus({ preventScroll: true });
    if (calm.matches) return;
    const to = slip.getBoundingClientRect();
    slip.animate([
      { transform: `translate(${from.left - to.left}px, ${from.top - to.top}px) rotate(0deg)` },
      {},
    ], { duration: 520, easing: "cubic-bezier(.5, 0, .2, 1)" });
  }

  function act(t) {
    const you = agents[2];
    if (state(t) === "ready") claim(you, t);
    else if (t.claim === you.name) close(you, t);
    else release(t);
    render();
  }

  // The parts are built once per board and filled on each beat, so that a
  // button keeps the focus.
  function deal() {
    tickets = plan.map((p, i) => ({ ...p, id: base + i + 1, by: p.by.map((n) => base + n), claim: "", closed: false }));
    base += plan.length;
    $(".spike ol").replaceChildren();
    $(".rail").replaceChildren(...tickets.map((t) => {
      const li = make("li", "slot");
      t.el = make("div", "ticket");
      t.status = make("p", "status");
      t.button = make("button", "");
      t.button.type = "button";
      t.button.addEventListener("click", () => act(t));
      t.el.append(make("span", "no", t.id), make("h3", "", t.title), t.status, t.button);
      li.append(t.el);
      return li;
    }));
    claim(agents[0], tickets[0]);
    claim(agents[1], tickets[1]);
  }

  for (const agent of agents) {
    const li = make("li", "");
    agent.doing = make("span", "doing");
    li.append(make("b", "", agent.name), agent.doing);
    if (!agent.human) {
      agent.button = make("button", "");
      agent.button.type = "button";
      agent.button.addEventListener("click", () => {
        agent.stopped = !agent.stopped;
        render();
      });
      li.append(agent.button);
    }
    $(".crew ul").append(li);
  }

  function render() {
    for (const t of tickets) {
      const s = state(t);
      const mine = t.claim === "you";
      const orphan = s === "claimed" && agents.some((a) => a.name === t.claim && a.stopped);
      t.el.dataset.state = s;
      t.status.textContent = s === "claimed" ? `Claimed by ${t.claim}`
        : s === "blocked" ? `Blocked by ${t.by.filter(isOpen).join(" and ")}` : "Ready";
      const label = s === "ready" ? "Claim" : s === "claimed" && mine ? "Close" : orphan ? "Release" : "";
      t.button.hidden = !label;
      t.button.textContent = label;
      t.button.setAttribute("aria-label", `${label} ticket ${t.id}, ${t.title}`);
    }
    for (const a of agents) {
      const t = held(a);
      a.doing.textContent = a.stopped ? (t ? `stopped, still holds ${t.id}` : "stopped")
        : t ? `on ticket ${t.id}` : a.human ? "claim a ready ticket" : "no ticket to do";
      if (a.button) {
        a.button.textContent = a.stopped ? "Start" : "Stop";
        a.button.setAttribute("aria-label", `${a.button.textContent} ${a.name}`);
      }
    }
    $(".pause").textContent = paused ? "Play" : "Pause";
    $(".again").hidden = tickets.some((t) => !t.closed);
  }

  function beat() {
    if (paused || document.hidden) return;
    for (const agent of agents) {
      if (agent.human || agent.stopped) continue;
      const t = held(agent);
      const next = tickets.find((o) => state(o) === "ready");
      if (!t && next) claim(agent, next);
      else if (t && --agent.left <= 0) close(agent, t);
      else continue;
      break; // one event a beat, so that each can be read
    }
    render();
  }

  $(".pause").addEventListener("click", () => { paused = !paused; render(); });
  $(".again").addEventListener("click", () => {
    deal();
    root.focus({ preventScroll: true });
    render();
  });

  root.hidden = false;
  deal();
  render();
  setInterval(beat, 1000);
})();
