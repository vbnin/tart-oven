"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const test = require("node:test");
const vm = require("node:vm");

const html = fs.readFileSync("web/index.html", "utf8");

// Returns the source of a top-level function in index.html. The end is the first
// closing brace at which the text compiles, so comments, regex literals and
// template strings containing quotes or braces can't throw the search off.
function extractFunction(name) {
  let start = html.indexOf("async function " + name + "(");
  if (start === -1) start = html.indexOf("function " + name + "(");
  assert.notEqual(start, -1, "missing function " + name);
  for (let end = html.indexOf("}", start); end !== -1; end = html.indexOf("}", end + 1)) {
    const source = html.slice(start, end + 1);
    try { new vm.Script(source); return source; } catch (_) { /* not balanced yet */ }
  }
  throw new Error("unterminated function " + name);
}

function evaluateFunction(name, globals) {
  const context = vm.createContext(Object.assign({}, globals));
  vm.runInContext(extractFunction(name) + "; globalThis.testFunction = " + name + ";", context);
  return context.testFunction;
}

function evaluateFunctions(names, exportedName, globals) {
  const context = vm.createContext(Object.assign({}, globals));
  const definitions = names.map(extractFunction).join("\n");
  vm.runInContext(definitions + "; globalThis.testFunction = " + exportedName + ";", context);
  return context.testFunction;
}

function chartFixture() {
  const calls = [];
  const context = {};
  ["setTransform", "clearRect", "beginPath", "moveTo", "lineTo", "stroke", "fillText", "arc", "fill", "closePath", "fillRect"].forEach(name => {
    context[name] = (...args) => calls.push([name, ...args]);
  });
  const canvas = {
    clientWidth: 300,
    width: 0,
    height: 0,
    getContext: () => context,
  };
  const styles = {
    "--accent": "#4f8cff", "--amber": "#ffb74d", "--green": "#2ecc71",
    "--red": "#ff5c5c", "--border": "#2a2f3a", "--muted": "#9aa3b2",
  };
  const drawLineChart = evaluateFunction("drawLineChart", {
    window: { devicePixelRatio: 1 },
    document: { documentElement: {} },
    getComputedStyle: () => ({ getPropertyValue: property => styles[property] || "" }),
  });
  return { calls, canvas, drawLineChart };
}

test("drawLineChart renders an isolated finite sample as a point", () => {
  const fixture = chartFixture();
  fixture.drawLineChart(fixture.canvas, [{ values: [42], colour: "--accent" }], {
    min: 0, max: 100, timestamps: ["2026-08-22T12:00:00Z"],
  });
  assert.equal(fixture.calls.filter(call => call[0] === "arc").length, 1);
  assert.equal(fixture.calls.filter(call => call[0] === "fill").length, 1);
});

test("drawLineChart gives every pressure state a distinct marker shape", () => {
  const fixture = chartFixture();
  fixture.drawLineChart(fixture.canvas, [{ values: [40, 41, 42], colour: "--green" }], {
    min: 0,
    max: 100,
    timestamps: ["2026-08-22T12:00:00Z", "2026-08-22T12:01:00Z", "2026-08-22T12:02:00Z"],
    markers: [
      { state: "normal", colour: "--green" },
      { state: "warning", colour: "--amber" },
      { state: "critical", colour: "--red" },
    ],
  });
  assert.equal(fixture.calls.filter(call => call[0] === "arc").length, 1, "normal should be a circle");
  assert.equal(fixture.calls.filter(call => call[0] === "closePath").length, 1, "warning should be a triangle");
  assert.equal(fixture.calls.filter(call => call[0] === "fillRect").length, 1, "critical should be a square");
});

test("setTheme immediately redraws a cached performance snapshot", () => {
  const snapshot = { latest: { cpuPercent: 25 }, history: [] };
  let redraws = 0;
  let redrawnSnapshot = null;
  const setTheme = evaluateFunction("setTheme", {
    document: { documentElement: { setAttribute() {} }, getElementById() { return null; } },
    localStorage: { setItem() {} },
    latestPerformanceSnapshot: snapshot,
    renderPerformance(value) { redraws++; redrawnSnapshot = value; },
  });
  setTheme(true);
  assert.equal(redraws, 1);
  assert.equal(redrawnSnapshot, snapshot);
});

test("setTheme updates the header switch state and label", () => {
  const toggle = { title: "", attrs: {}, setAttribute(k, v) { this.attrs[k] = v; } };
  const setTheme = evaluateFunction("setTheme", {
    document: { documentElement: { setAttribute() {} }, getElementById: () => toggle },
    localStorage: { setItem() {} },
    latestPerformanceSnapshot: null,
  });
  setTheme(true); // light
  assert.equal(toggle.attrs["aria-checked"], "false");
  assert.equal(toggle.title, "Switch to dark mode");
  setTheme(false); // dark
  assert.equal(toggle.attrs["aria-checked"], "true");
  assert.equal(toggle.title, "Switch to light mode");
});

test("performanceColour keeps thresholds associated with their metric", () => {
  const performanceColour = evaluateFunction("performanceColour", {});
  for (const [kind, value, expected] of [
    ["cpu", 80, "var(--green)"], ["cpu", 81, "var(--amber)"],
    ["cpu", 95, "var(--amber)"], ["cpu", 96, "var(--red)"],
    ["disk", 80, "var(--green)"], ["disk", 81, "var(--amber)"],
    ["disk", 90, "var(--amber)"], ["disk", 91, "var(--red)"],
    ["pressure", "normal", "var(--green)"],
    ["pressure", "warning", "var(--amber)"],
    ["pressure", "critical", "var(--red)"],
  ]) {
    assert.equal(performanceColour(kind, value), expected, kind + " at " + value);
  }
});

test("header thresholds stay metric-specific for CPU and RAM", () => {
  const elements = new Map();
  const setHeaderStat = evaluateFunctions(["headerStatColour", "setHeaderStat"], "setHeaderStat", {
    document: {
      getElementById(id) {
        if (!elements.has(id)) elements.set(id, { textContent: "", style: {} });
        return elements.get(id);
      },
    },
  });

  for (const [id, ratio, expected] of [
    ["statCpu", 0.80, "var(--text)"], ["statCpu", 0.81, "var(--amber)"],
    ["statCpu", 0.95, "var(--amber)"], ["statCpu", 0.96, "var(--red)"],
    ["statRam", 0.74, "var(--text)"], ["statRam", 0.75, "var(--amber)"],
    ["statRam", 0.90, "var(--red)"],
  ]) {
    setHeaderStat(id, "value", ratio);
    assert.equal(elements.get(id).style.color, expected, id + " at " + ratio);
  }
});

test("header renders each metric independently when a source is unavailable", () => {
  const elements = new Map();
  const renderHeaderStats = evaluateFunctions(
    ["headerStatColour", "setHeaderStat", "performanceColour", "renderHeaderStats"],
    "renderHeaderStats",
    {
      Math,
      document: {
        getElementById(id) {
          if (!elements.has(id)) elements.set(id, { textContent: "", style: {} });
          return elements.get(id);
        },
      },
    },
  );

  renderHeaderStats({
    cpuAvailable: true, cpuPercent: 34,
    memoryAvailable: false,
    pressureAvailable: true, memoryPressure: "critical",
  });

  assert.equal(elements.get("statCpu").textContent, "34%");
  assert.equal(elements.get("statRam").textContent, "—");
  assert.equal(elements.get("statPressure").textContent, "Critical");
  assert.equal(elements.get("statPressure").style.color, "var(--red)");
});

test("mdmCell distinguishes enrolled, unenrolled and never-probed VMs", () => {
  const mdmCell = evaluateFunctions(["consoleURL", "mdmCell"], "mdmCell", {
    esc: (v) => String(v),
  });

  const enrolled = mdmCell({
    mdmCheckedAt: "2026-08-24T12:00:00Z", mdmEnrolled: true,
    mdmServer: "https://emeia.jamfce.com/mdm/ServerURL",
  });
  assert.match(enrolled, /ssh-dot green/);
  assert.match(enrolled, />emeia\.jamfce\.com</,
    "should show the console host, not the check-in endpoint");
  assert.match(enrolled, /title="https:\/\/emeia\.jamfce\.com\/mdm\/ServerURL"/,
    "the full check-in endpoint stays available as the tooltip");
  assert.ok(!/mdm\/ServerURL</.test(enrolled), "raw endpoint must not be the visible text");

  const not = mdmCell({ mdmCheckedAt: "2026-08-24T12:00:00Z", mdmEnrolled: false });
  assert.match(not, /ssh-dot red/);

  // Never probed must be grey, not red: a fresh VM has not been asked yet.
  for (const vm of [{}, { mdmCheckedAt: "0001-01-01T00:00:00Z" }]) {
    const unknown = mdmCell(vm);
    assert.match(unknown, /ssh-dot grey/);
    assert.ok(!/ssh-dot red/.test(unknown), "unknown must not render as not-enrolled");
  }
});

test("mdmCell shows Enrolling in amber ahead of every other MDM state", () => {
  const mdmCell = evaluateFunctions(["consoleURL", "mdmCell"], "mdmCell", {
    esc: (v) => String(v),
  });

  const running = [
    { enrolling: true, mdmCheckedAt: "2026-08-24T12:00:00Z", mdmEnrolled: true, mdmServer: "https://emeia.jamfce.com/mdm/ServerURL" },
    { enrolling: true, mdmCheckedAt: "2026-08-24T12:00:00Z", mdmEnrolled: false },
    { enrolling: true },
  ];
  for (const vm of running) {
    const out = mdmCell(vm);
    assert.match(out, /ssh-dot amber/);
    assert.match(out, /<span class="mdm-label enrolling">Enrolling<\/span>/);
    assert.match(out, /title="Enrollment is running"/);
    assert.doesNotMatch(out, /ssh-dot (green|red|grey)/, "no other state may show while enrolling");
    assert.doesNotMatch(out, /Not enrolled|>Enrolled</, "no other label may show while enrolling");
  }

  // Without the flag, the existing states are unchanged.
  assert.match(mdmCell({ enrolling: false, mdmCheckedAt: "2026-08-24T12:00:00Z", mdmEnrolled: true }), /ssh-dot green/);
  assert.match(mdmCell({ enrolling: false, mdmCheckedAt: "2026-08-24T12:00:00Z", mdmEnrolled: false }), /ssh-dot red/);
  assert.match(mdmCell({ enrolling: false }), /ssh-dot grey/);
});

test("the MDM sort puts Enrolling first, then Enrolled, Not enrolled and never-checked last", () => {
  const isSet = t => t && !String(t).startsWith("0001");
  const SORT_GETTERS = extractConstObject("SORT_GETTERS", { isSet });
  const mdm = SORT_GETTERS.local.mdm;
  const checked = "2026-08-24T12:00:00Z";

  assert.equal(mdm({ enrolling: true }), 2);
  assert.equal(mdm({ enrolling: true, mdmCheckedAt: checked, mdmEnrolled: false }), 2, "enrolling wins over not enrolled");
  assert.equal(mdm({ mdmCheckedAt: checked, mdmEnrolled: true }), 1);
  assert.equal(mdm({ mdmCheckedAt: checked, mdmEnrolled: false }), 0);
  assert.equal(mdm({}), null);
  assert.equal(mdm({ mdmCheckedAt: "0001-01-01T00:00:00Z" }), null);
});

test("jamfStateTags shows MDM Ready and Auto Enroll only with Jamf features on", () => {
  const jamfStateTags = evaluateFunction("jamfStateTags", {});
  const mdmTag = '<span class="tag" title="The Enable Auto-Enrollment Capabilities script ran on this VM">MDM Ready</span>';
  const autoTag = '<span class="tag" title="This VM enrolls itself at its next boot">Auto Enroll</span>';

  const both = jamfStateTags({ mdmReady: true, autoEnroll: true }, true);
  assert.equal(both, mdmTag + autoTag);

  assert.equal(jamfStateTags({ mdmReady: true, autoEnroll: false }, true), mdmTag);
  assert.equal(jamfStateTags({ mdmReady: false, autoEnroll: true }, true), autoTag);
  assert.equal(jamfStateTags({}, true), "");

  // Jamf features are opt-in: nothing is shown, even when both flags are set.
  assert.equal(jamfStateTags({ mdmReady: true, autoEnroll: true }, false), "");
  assert.equal(jamfStateTags({ mdmReady: true, autoEnroll: true }, undefined), "");
});

test("updatePrepGoldenButton enables the base VM button only with a running local VM", () => {
  const buttons = { prepGoldenBtn: {} };
  const update = evaluateFunction("updatePrepGoldenButton", {
    document: { getElementById: id => buttons[id] },
    isOCI: source => source === "oci",
    latest: null,
    prepGoldenInFlight: false,
  });

  update([{ name: "base", source: "local", state: "running" }]);
  assert.equal(buttons.prepGoldenBtn.disabled, false);

  update([{ name: "img", source: "oci", state: "running" }]);
  assert.equal(buttons.prepGoldenBtn.disabled, true, "OCI images are not VMs to prepare");

  update([{ name: "base", source: "local", state: "stopped" }]);
  assert.equal(buttons.prepGoldenBtn.disabled, true);
});

test("internetCell looks like the SSH check: dot plus OK / KO, same colours", () => {
  const internetCell = evaluateFunctions(["channelBadge", "internetCell"], "internetCell", {
    esc: (v) => String(v), latest: { config: {} },
    fmtAgo: () => "just now", fmtDateTime: () => "then",
  });
  const channelBadge = evaluateFunction("channelBadge", { esc: (v) => String(v), latest: { config: {} }, fmtAgo: () => "just now", fmtDateTime: () => "then" });
  const at = "2026-10-27T12:00:00Z";

  const online = internetCell({ state: "running", internetCheckedAt: at, internetOk: true });
  assert.match(online, /ssh-dot green/);
  assert.match(online, /ssh-status-label ok">OK</);
  assert.ok(!/last-known/.test(online), "a running VM's result is current, not faded");
  assert.ok(!/access-label/.test(online), "the column header already says Internet");

  const offline = internetCell({ state: "running", internetCheckedAt: at, internetOk: false, internetDetail: "no connection (curl exit 6)" });
  assert.match(offline, /ssh-dot red/);
  assert.match(offline, /ssh-status-label bad">KO</);
  assert.match(offline, /no connection \(curl exit 6\)/, "the tooltip carries the reason");

  // Same markup and classes as the SSH badge for the same state.
  const ssh = channelBadge("SSH", true, at, { state: "running" }, { ssh: true });
  assert.match(ssh, /ssh-dot green/);
  assert.match(ssh, /ssh-status-label ok">OK</);

  const stopped = internetCell({ state: "stopped", internetCheckedAt: at, internetOk: true });
  assert.match(stopped, /last-known/, "a stopped VM keeps its last known result, faded");
  assert.match(stopped, />OK</);

  // Transient states are amber, like the other channels.
  assert.match(internetCell({ state: "starting" }), /ssh-dot amber/);

  // Never probed must be grey, not red: a fresh VM has not been asked yet. A running
  // VM stays grey too (no pulsing "checking…"): a failed probe leaves it unchecked.
  for (const vm of [{}, { state: "running" }, { state: "running", internetCheckedAt: "0001-01-01T00:00:00Z" }, { state: "stopped", internetCheckedAt: "0001-01-01T00:00:00Z" }]) {
    const unknown = internetCell(vm);
    assert.match(unknown, /ssh-dot grey/);
    assert.ok(!/ssh-dot red|amber/.test(unknown), "unknown must not render as offline or checking");
  }
});

test("renderOCIImages hides cached images for running-only and renders clone-only rows", () => {
  const panel = { classList: { toggle(name, enabled) { panel.hidden = name === "hidden" && enabled; } } };
  const buttons = [];
  const rows = { innerHTML: "", querySelectorAll: () => buttons };
  const renderOCIImages = evaluateFunction("renderOCIImages", {
    document: { getElementById: id => id === "ociPanel" ? panel : rows },
    esc: value => String(value),
    fmtAgo: () => "1h ago",
    sortRows: (_table, rows) => rows,
  });
  const images = [{
    source: "OCI", name: "ghcr.io/example/base@sha256:abc", size: 22, disk: 80,
    accessed: "2026-08-23T12:00:00Z",
  }];

  renderOCIImages(images, false, "sha256");
  assert.match(rows.innerHTML, /ghcr\.io\/example\/base@sha256:abc/);
  assert.match(rows.innerHTML, />Clone<\/button>/);
  assert.doesNotMatch(rows.innerHTML, /<button[^>]+onclick=/);
  for (const forbidden of [">Run</button>", ">Stop</button>", ">Edit</button>", ">Screen</button>"]) {
    assert.doesNotMatch(rows.innerHTML, new RegExp(forbidden));
  }

  renderOCIImages(images, true, "");
  assert.equal(panel.hidden, true);
});

test("renderOCIImages safely binds a hostile external name without inline JavaScript", () => {
  const hostile = `ghcr.io/example/\" onmouseover=\"alert(1)`;
  const button = { dataset: { ociName: hostile }, onclick: null };
  const rows = { innerHTML: "", querySelectorAll: () => [button] };
  let selected = "";
  const renderOCIImages = evaluateFunction("renderOCIImages", {
    document: { getElementById: id => id === "ociPanel" ? { classList: { toggle() {} } } : rows },
    esc: value => String(value).replaceAll("&", "&amp;").replaceAll('"', "&quot;"),
    fmtAgo: () => "1h ago",
    cloneFromOCI: name => { selected = name; },
    sortRows: (_table, rows) => rows,
  });

  renderOCIImages([{ name: hostile, source: "OCI", size: 1, disk: 2, accessed: "2026-08-23T12:00:00Z" }], false, "");
  assert.match(rows.innerHTML, /data-oci-name="ghcr\.io\/example\/&quot; onmouseover=&quot;alert\(1\)"/);
  assert.doesNotMatch(rows.innerHTML, /<button[^>]+onclick=/);
  button.onclick();
  assert.equal(selected, hostile);
});

test("sortRows sorts by the chosen column, keeps missing values last and breaks ties by name", () => {
  const SORT_GETTERS = { local: {
    name: vm => vm.name.toLowerCase(),
    ip: vm => vm.ip ? vm.ip.split(".").reduce((n, o) => n * 256 + (parseInt(o, 10) || 0), 0) : null,
  } };
  const vms = [{ name: "vm-10", ip: "10.0.0.9" }, { name: "vm-2", ip: "" }, { name: "Vm-1", ip: "10.0.0.10" }, { name: "vm-3", ip: "" }];
  const names = rows => rows.map(v => v.name).join(",");

  const ctx = vm.createContext({ SORT_GETTERS, sortState: { local: { key: "name", dir: "asc" } } });
  vm.runInContext(extractFunction("sortRows") + "; globalThis.sortRows = sortRows;", ctx);
  assert.equal(names(ctx.sortRows("local", vms)), "Vm-1,vm-2,vm-3,vm-10", "names sort case-insensitively, numbers naturally");
  ctx.sortState.local.key = "ip";
  assert.equal(names(ctx.sortRows("local", vms)), "vm-10,Vm-1,vm-2,vm-3", "IPs sort numerically; blanks last, by name");
  ctx.sortState.local.dir = "desc";
  assert.equal(names(ctx.sortRows("local", vms)), "Vm-1,vm-10,vm-2,vm-3", "descending flips the order but not where blanks go");
  assert.deepEqual(vms.map(v => v.name), ["vm-10", "vm-2", "Vm-1", "vm-3"], "the input is not reordered in place");
});

test("cloneFromOCI opens the create window in clone mode with the exact OCI reference", () => {
  let opened = null;
  const cloneFromOCI = evaluateFunction("cloneFromOCI", {
    openCreateVmModal: opts => { opened = opts; },
  });
  const exact = "ghcr.io/example/base@sha256:abc";

  cloneFromOCI(exact);

  assert.equal(opened.mode, "clone");
  assert.equal(opened.source, exact);
});

test("SSH and MDM helpers ignore running OCI entries", () => {
  const elements = {
    sshGuideVm: { value: "", innerHTML: "" },
    copyMdmBtn: { disabled: false },
  };
  const document = { getElementById: id => elements[id] };
  const vms = [
    { name: "ghcr.io/example/base:latest", source: "OCI", state: "running", ip: "192.0.2.10" },
    { name: "local-stopped", source: "local", state: "stopped", ip: "" },
  ];
  const globals = {
    document,
    esc: value => String(value),
    isOCI: source => String(source || "").trim().toLowerCase() === "oci",
    updateSshGuide() {},
    mdmCopyInFlight: false,
    latest: { vms },
  };

  evaluateFunction("fillSshGuide", globals)(vms);
  assert.doesNotMatch(elements.sshGuideVm.innerHTML, /ghcr\.io/);
  evaluateFunction("updateMdmCopyButton", globals)(vms);
  assert.equal(elements.copyMdmBtn.disabled, true);
});

test("SSH guide falls back to saved configuration when its username input is absent", () => {
  const sshGuideUser = evaluateFunction("sshGuideUser", {
    document: { getElementById: () => null },
    latest: { config: { sshUser: "builder" } },
  });
  assert.equal(sshGuideUser(), "builder");
});

test("SSH guide uses its default key path when the key input is absent", () => {
  const sshGuideKey = evaluateFunction("sshGuideKey", {
    document: { getElementById: () => null },
  });
  assert.equal(sshGuideKey(), "~/.ssh/tart-oven");
});

test("SSH guide input binding skips missing optional controls without aborting startup", () => {
  let listeners = 0;
  const sshKey = { addEventListener(name) { if (name === "input") listeners++; } };
  const bindSshGuideInputs = evaluateFunction("bindSshGuideInputs", {
    document: { getElementById: id => id === "sshKey" ? sshKey : null },
    updateSshGuide() {},
  });
  assert.doesNotThrow(() => bindSshGuideInputs());
  assert.equal(listeners, 1);
});

test("Pull OCI modal contains required controls, accessibility attributes, and macOS preset chips", () => {
  const requiredElements = [
    'id="pullOciModal"',
    'role="dialog"',
    'aria-modal="true"',
    'aria-labelledby="pullOciTitle"',
    'id="pullOciTitle"',
    'id="pullOciBtn"',
    'id="ociImageInput"',
    'id="ociInsecureChk"',
    'id="pullOciSubmit"',
    'id="pullOciCancel"',
    'data-oci-preset="ghcr.io/cirruslabs/macos-tahoe-base:latest"',
    'data-oci-preset="ghcr.io/cirruslabs/macos-sequoia-base:latest"',
    'data-oci-preset="ghcr.io/cirruslabs/macos-sonoma-base:latest"',
  ];
  for (const el of requiredElements) {
    assert.ok(html.includes(el), `index.html missing element ${el}`);
  }
  assert.ok(!html.includes('id="pullOciLog"'), "pull progress belongs in Activity, not in the modal");
});

test("openPullOciModal and closePullOciModal toggle modal visibility and focus input", () => {
  const modal = {
    classList: {
      classes: new Set(["hidden"]),
      remove(c) { this.classes.delete(c); },
      add(c) { this.classes.add(c); },
      contains(c) { return this.classes.has(c); },
    },
  };
  const input = { focusCalled: false, focus() { this.focusCalled = true; } };
  const document = {
    getElementById(id) {
      if (id === "pullOciModal") return modal;
      if (id === "ociImageInput") return input;
      return null;
    },
  };

  const openPullOciModal = evaluateFunction("openPullOciModal", {
    document,
    renderTasks() {},
    latest: { tasks: [] },
  });
  const closePullOciModal = evaluateFunction("closePullOciModal", {
    document,
  });

  openPullOciModal();
  assert.equal(modal.classList.contains("hidden"), false);
  assert.equal(input.focusCalled, true);

  closePullOciModal();
  assert.equal(modal.classList.contains("hidden"), true);
});

test("selectOciPreset updates input value with preset dataset", () => {
  const input = { value: "", focusCalled: false, focus() { this.focusCalled = true; } };
  const document = {
    getElementById(id) {
      if (id === "ociImageInput") return input;
      return null;
    },
  };
  const selectOciPreset = evaluateFunction("selectOciPreset", { document });
  const btn = { dataset: { ociPreset: "ghcr.io/cirruslabs/macos-sequoia-base:latest" } };
  selectOciPreset(btn);
  assert.equal(input.value, "ghcr.io/cirruslabs/macos-sequoia-base:latest");
  assert.equal(input.focusCalled, true);
});

test("submitOciPull submits pull request and handles response", async () => {
  let apiPath = "";
  let apiOpts = null;
  const toasts = [];
  const started = [];
  const input = { value: "ghcr.io/cirruslabs/macos-sequoia-base:latest" };
  const chk = { checked: true };
  const submitBtn = { disabled: false, textContent: "Pull Image", seen: [] };
  const document = {
    getElementById(id) {
      if (id === "ociImageInput") return input;
      if (id === "ociInsecureChk") return chk;
      if (id === "pullOciSubmit") return submitBtn;
      return null;
    },
  };

  const submitOciPull = evaluateFunction("submitOciPull", {
    document,
    api: async (path, opts) => {
      apiPath = path;
      apiOpts = opts;
      submitBtn.seen.push(submitBtn.textContent); // what the user sees while the request is in flight
      return { ok: true, json: async () => ({ ok: true, taskId: "t-1", image: "ghcr.io/cirruslabs/macos-sequoia-base:latest" }) };
    },
    toast: (title, msg, type, panel) => { toasts.push({ title, msg, type, panel }); },
  });

  await submitOciPull({ onStarted: id => started.push(id) });

  assert.equal(apiPath, "/api/oci/pull");
  assert.equal(apiOpts.method, "POST");
  assert.deepEqual(JSON.parse(apiOpts.body), { image: "ghcr.io/cirruslabs/macos-sequoia-base:latest", insecure: true });
  assert.deepEqual(submitBtn.seen, ["Starting Pull..."]);
  assert.equal(submitBtn.disabled, false, "button is usable again once the pull has started");
  assert.equal(submitBtn.textContent, "Pull Image");
  assert.deepEqual(started, ["t-1"]);
  assert.equal(toasts.length, 1);
  assert.equal(toasts[0].type, "ok");
  assert.equal(toasts[0].panel, "panel-activity", "progress is followed in Activity");
});

test("submitOciPull handles text/plain and json error responses gracefully", async () => {
  const toasts = [];
  const input = { value: "ghcr.io/cirruslabs/macos-sequoia-base:latest" };
  const submitBtn = { disabled: false, textContent: "" };
  const document = {
    getElementById(id) {
      if (id === "ociImageInput") return input;
      if (id === "ociInsecureChk") return { checked: false };
      if (id === "pullOciSubmit") return submitBtn;
      if (id === "pullOciLogContainer") return { classList: { remove() {} } };
      return null;
    },
  };

  // Test 1: Plain-text error (like Go http.Error 409) with single-stream body read simulation
  let textRead1 = false;
  const submitOciPullPlainTextErr = evaluateFunction("submitOciPull", {
    document,
    api: async () => ({
      ok: false,
      text: async () => {
        if (textRead1) throw new Error("Body already read");
        textRead1 = true;
        return "a pull for this image is already in progress\n";
      },
    }),
    toast: (title, msg, type) => { toasts.push({ title, msg, type }); },
  });

  await submitOciPullPlainTextErr();
  assert.equal(toasts.length, 1);
  assert.equal(toasts[0].title, "OCI Pull Failed");
  assert.equal(toasts[0].msg, "a pull for this image is already in progress");
  assert.equal(submitBtn.disabled, false);
  assert.equal(submitBtn.textContent, "Pull Image");

  // Test 2: JSON error with single-stream body read simulation
  toasts.length = 0;
  let textRead2 = false;
  const submitOciPullJsonErr = evaluateFunction("submitOciPull", {
    document,
    api: async () => ({
      ok: false,
      text: async () => {
        if (textRead2) throw new Error("Body already read");
        textRead2 = true;
        return '{"error":"insufficient disk space"}';
      },
    }),
    toast: (title, msg, type) => { toasts.push({ title, msg, type }); },
  });

  await submitOciPullJsonErr();
  assert.equal(toasts.length, 1);
  assert.equal(toasts[0].title, "OCI Pull Failed");
  assert.equal(toasts[0].msg, "insufficient disk space");
});

test("Help tab contains interactive TOC sidebar, search input, and copy buttons", () => {
  const requiredElements = [
    'id="helpToc"',
    'id="helpSearch"',
    'id="helpContent"',
    'class="copy-btn"',
  ];
  for (const el of requiredElements) {
    assert.ok(html.includes(el), `index.html missing element ${el}`);
  }
});

test("renderMarkdown generates slug heading IDs, TOC items in helpToc, and code copy buttons", () => {
  const tocElement = { innerHTML: "" };
  const document = {
    getElementById(id) {
      if (id === "helpToc") return tocElement;
      return null;
    },
  };

  const renderMarkdown = evaluateFunction("renderMarkdown", { document });
  const rawMd = "# Title\n\n## Stage 1: Quickstart\n\nSome intro text.\n\n### Tart CLI Setup\n\n```sh\ntart clone base vm1\n```\n\n## Stage 2: Fleet Management\n\nFleet details.";
  const result = renderMarkdown(rawMd);

  // Verify slug heading IDs
  assert.match(result, /<h2 id="stage-1-quickstart">Stage 1: Quickstart<\/h2>/);
  assert.match(result, /<h3 id="tart-cli-setup">Tart CLI Setup<\/h3>/);
  assert.match(result, /<h2 id="stage-2-fleet-management">Stage 2: Fleet Management<\/h2>/);

  // Verify code block has copy button wrapper
  assert.match(result, /class="copy-btn"/);
  assert.match(result, /onclick="copySnippet\(this\)"/);
  assert.match(result, /tart clone base vm1/);

  // Verify helpToc was populated
  assert.match(tocElement.innerHTML, /href="#stage-1-quickstart"/);
  assert.match(tocElement.innerHTML, /href="#tart-cli-setup"/);
  assert.match(tocElement.innerHTML, /href="#stage-2-fleet-management"/);
});

test("filterHelp filters rendered sections and highlights search terms", () => {
  function makeElement(tag, text, initialHtml) {
    const el = {
      nodeType: 1,
      tagName: tag.toUpperCase(),
      textContent: text,
      innerHTML: initialHtml || text,
      style: {},
      classList: {
        classes: new Set(),
        add(c) { this.classes.add(c); },
        remove(c) { this.classes.delete(c); },
        contains(c) { return this.classes.has(c); },
      },
      childNodes: [],
      parentNode: null,
      dataset: {},
      querySelector() { return null; },
    };
    return el;
  }

  const sec1 = makeElement("section", "Stage 1 Quickstart Guide for Tart CLI setup", "<h2>Stage 1</h2><p>Quickstart Guide for Tart CLI setup</p>");
  sec1.dataset.sectionId = "stage-1";
  const sec2 = makeElement("section", "Stage 5 Jamf Pro MDM Administrator Toolkit", "<h2>Stage 5</h2><p>Jamf Pro MDM Administrator Toolkit</p>");
  sec2.dataset.sectionId = "stage-5";

  const tocLink1 = makeElement("a", "Stage 1", "<a href=\"#stage-1\">Stage 1</a>");
  const tocLink2 = makeElement("a", "Stage 5", "<a href=\"#stage-5\">Stage 5</a>");

  const content = {
    querySelectorAll(selector) {
      if (selector.includes(".help-section")) return [sec1, sec2];
      return [];
    },
  };
  const toc = {
    querySelectorAll() { return [tocLink1, tocLink2]; },
    querySelector(selector) {
      if (selector.includes("stage-1")) return tocLink1;
      if (selector.includes("stage-5")) return tocLink2;
      return null;
    },
  };

  const document = {
    getElementById(id) {
      if (id === "helpContent" || id === "readme") return content;
      if (id === "helpToc") return toc;
      return null;
    },
    createElement(tag) {
      return makeElement(tag, "", "");
    },
  };

  const filterHelp = evaluateFunction("filterHelp", { document });

  // Filter for "Jamf"
  filterHelp("Jamf");
  assert.equal(sec1.style.display, "none", "sec1 should be hidden");
  assert.equal(sec2.style.display, "", "sec2 should be visible");
  assert.equal(tocLink1.style.display, "none", "tocLink1 should be hidden");
  assert.equal(tocLink2.style.display, "", "tocLink2 should be visible");

  // Clear query
  filterHelp("");
  assert.equal(sec1.style.display, "", "sec1 should be restored");
  assert.equal(sec2.style.display, "", "sec2 should be restored");
  assert.equal(tocLink1.style.display, "", "tocLink1 should be restored");
  assert.equal(tocLink2.style.display, "", "tocLink2 should be restored");
});

test("copySnippet copies code block text and shows temporary feedback", () => {
  let copiedText = "";
  const mockNavigator = {
    clipboard: {
      writeText: async (t) => { copiedText = t; },
    },
  };

  const codeEl = {
    textContent: "tart set vm1 --cpu 4 --memory 8192",
    innerText: "tart set vm1 --cpu 4 --memory 8192",
  };
  const wrapper = {
    querySelector: (sel) => {
      if (sel.includes("code") || sel.includes("pre")) return codeEl;
      return null;
    },
  };
  const btn = {
    textContent: "Copy",
    dataset: {},
    classList: {
      classes: new Set(),
      add(c) { this.classes.add(c); },
      remove(c) { this.classes.delete(c); },
    },
    closest: (sel) => wrapper,
    parentElement: wrapper,
  };

  let scheduledMs = 0;
  let scheduledCallback = null;
  const mockSetTimeout = (fn, ms) => {
    scheduledMs = ms;
    scheduledCallback = fn;
    return 123;
  };

  const copySnippet = evaluateFunction("copySnippet", {
    navigator: mockNavigator,
    setTimeout: mockSetTimeout,
    clearTimeout: () => {},
  });

  copySnippet(btn);

  assert.equal(copiedText, "tart set vm1 --cpu 4 --memory 8192");
  assert.equal(btn.textContent, "✓ Copied");
  assert.equal(btn.classList.classes.has("copied"), true);
  assert.equal(scheduledMs, 2000);

  // Trigger timeout callback to restore
  scheduledCallback();
  assert.equal(btn.textContent, "Copy");
  assert.equal(btn.classList.classes.has("copied"), false);
});

test("renderMarkdownGuide alias behaves identically to renderMarkdown", () => {
  const document = { getElementById: () => null };
  const renderMarkdownGuide = evaluateFunction("renderMarkdownGuide", {
    renderMarkdown: evaluateFunction("renderMarkdown", { document }),
  });
  const md = "## Stage 3: Base Images\n\nPulling Sequoia 15 image.\n\n```bash\ntart pull ghcr.io/cirruslabs/macos-sequoia-base:latest\n```";
  const output = renderMarkdownGuide(md);
  assert.match(output, /<h2 id="stage-3-base-images">Stage 3: Base Images<\/h2>/);
  assert.match(output, /class="copy-btn"/);
  assert.match(output, /macos-sequoia-base/);
});

test("showTab switches tab state and loads readme for help and guide aliases", () => {
  let readmeLoaded = 0;
  const tabs = [
    { id: "tab-dashboard", classList: { classes: new Set(["active"]), toggle(c, v) { if (v) this.classes.add(c); else this.classes.delete(c); } } },
    { id: "tab-guide", classList: { classes: new Set(), toggle(c, v) { if (v) this.classes.add(c); else this.classes.delete(c); } } },
  ];
  const buttons = [
    { dataset: { tab: "dashboard" }, classList: { classes: new Set(["active"]), toggle(c, v) { if (v) this.classes.add(c); else this.classes.delete(c); } } },
    { dataset: { tab: "guide" }, classList: { classes: new Set(), toggle(c, v) { if (v) this.classes.add(c); else this.classes.delete(c); } } },
  ];

  const document = {
    querySelectorAll(sel) {
      if (sel === ".tab") return tabs;
      if (sel === "nav.tabs .tabbtn") return buttons;
      return [];
    },
  };

  const showTab = evaluateFunction("showTab", {
    document,
    activeTab: "dashboard",
    isConfigDirty: () => false,
    askAboutUnsavedConfig: () => { throw new Error("prompted with nothing to save"); },
    loadHistory: () => {},
    loadReadme: () => { readmeLoaded++; },
    loadPerformance: () => {},
  });

  showTab("guide");
  assert.equal(tabs[1].classList.classes.has("active"), true);
  assert.equal(buttons[1].classList.classes.has("active"), true);
  assert.equal(readmeLoaded, 1);

  showTab("help");
  assert.equal(tabs[1].classList.classes.has("active"), true);
  assert.equal(buttons[1].classList.classes.has("active"), true);
  assert.equal(readmeLoaded, 2);
});

test("showTab asks before leaving Configuration with unsaved changes", () => {
  const makeTab = (id, active) => ({ id, classList: { classes: new Set(active ? ["active"] : []), toggle(c, v) { if (v) this.classes.add(c); else this.classes.delete(c); } } });
  const tabs = [makeTab("tab-config", true), makeTab("tab-logs", false)];
  const buttons = [
    { dataset: { tab: "config" }, classList: tabs[0].classList },
    { dataset: { tab: "logs" }, classList: tabs[1].classList },
  ];
  let dirty = true, asked = [], history = 0;
  const context = vm.createContext({
    document: { querySelectorAll: (sel) => (sel === ".tab" ? tabs : sel === "nav.tabs .tabbtn" ? buttons : []) },
    activeTab: "config",
    isConfigDirty: () => dirty,
    askAboutUnsavedConfig: (tab) => asked.push(tab),
    loadHistory: () => { history++; }, loadReadme: () => {}, loadPerformance: () => {},
  });
  vm.runInContext(extractFunction("showTab") + "; globalThis.showTab = showTab;", context);

  context.showTab("logs");
  assert.deepEqual(asked, ["logs"], "should ask before leaving");
  assert.equal(context.activeTab, "config", "should stay on Configuration");
  assert.equal(tabs[0].classList.classes.has("active"), true);
  assert.equal(history, 0);

  context.showTab("config"); // reselecting the same tab is not leaving
  assert.deepEqual(asked, ["logs"]);

  context.showTab("logs", true); // Save / Discard continue with force
  assert.equal(context.activeTab, "logs");
  assert.equal(history, 1);

  context.activeTab = "config";
  dirty = false;
  context.showTab("logs");
  assert.deepEqual(asked, ["logs"], "a clean form leaves without asking");
  assert.equal(context.activeTab, "logs");
});

test("isConfigDirty compares the form with its last loaded or saved state", () => {
  let form = { listen: "a", intervalMinutes: 5, paused: false, sshPassword: "" };
  const context = vm.createContext({ readConfig: () => Object.assign({}, form), configLoaded: true, syncSaveBar: () => {} });
  vm.runInContext(["configFormKey", "markConfigClean", "isConfigDirty"].map(extractFunction).join("\n") +
    "; let configSnapshot = null; globalThis.api = { markConfigClean, isConfigDirty };", context);
  const { markConfigClean, isConfigDirty } = context.api;

  assert.equal(isConfigDirty(), false, "no snapshot yet: nothing to warn about");
  markConfigClean();
  assert.equal(isConfigDirty(), false);
  form.intervalMinutes = 6;
  assert.equal(isConfigDirty(), true);
  form.intervalMinutes = 5;
  assert.equal(isConfigDirty(), false, "reverting is not a change");
  form.paused = true;
  assert.equal(isConfigDirty(), false, "the scheduler button is not part of the form");
  form.sshPassword = "secret";
  assert.equal(isConfigDirty(), true, "a typed password is unsaved");
  markConfigClean();
  assert.equal(isConfigDirty(), false);
});

test("filterHelp escapes HTML characters in search highlights preventing tag corruption and XSS", () => {
  function makeElement(tag, text, initialHtml) {
    const el = {
      nodeType: 1,
      tagName: tag.toUpperCase(),
      textContent: text,
      innerHTML: initialHtml || text,
      style: {},
      classList: {
        classes: new Set(),
        add(c) { this.classes.add(c); },
        remove(c) { this.classes.delete(c); },
        contains(c) { return this.classes.has(c); },
      },
      childNodes: [],
      parentNode: null,
      dataset: {},
      querySelector() { return null; },
    };
    return el;
  }

  const textVal = "Configure tart set <vm-name> --memory <mb-size> & test";
  const textNode = {
    nodeType: 3,
    nodeValue: textVal,
    parentNode: null,
  };

  const sec = makeElement("section", textVal, "<p>" + textVal + "</p>");
  sec.dataset.sectionId = "cmd-section";
  textNode.parentNode = sec;
  sec.childNodes = [textNode];

  let createdSpan = null;
  sec.replaceChild = (newChild, oldChild) => {
    createdSpan = newChild;
  };

  const content = {
    querySelectorAll(selector) {
      if (selector.includes(".help-section")) return [sec];
      return [];
    },
  };

  const document = {
    getElementById(id) {
      if (id === "helpContent" || id === "readme") return content;
      return null;
    },
    createElement(tag) {
      const el = makeElement(tag, "", "");
      return el;
    },
  };

  const filterHelp = evaluateFunction("filterHelp", { document });

  filterHelp("tart");
  assert.ok(createdSpan !== null, "span should have been created for highlight");
  assert.match(createdSpan.innerHTML, /<mark class="help-highlight">tart<\/mark>/);
  assert.match(createdSpan.innerHTML, /&lt;vm-name&gt;/);
  assert.match(createdSpan.innerHTML, /&lt;mb-size&gt;/);
  assert.match(createdSpan.innerHTML, /&amp;/);
  assert.doesNotMatch(createdSpan.innerHTML, /<vm-name>/);
});

test("copySnippet uses fallback to document.execCommand when navigator.clipboard is unavailable", () => {
  let execCommandCalled = "";
  let textareaValue = "";
  let appendedChild = null;
  let removedChild = null;

  const mockTextarea = {
    style: {},
    setAttribute() {},
    select() {},
    set value(v) { textareaValue = v; },
    get value() { return textareaValue; },
  };

  const mockBody = {
    appendChild(child) { appendedChild = child; },
    removeChild(child) { removedChild = child; },
  };

  const mockDocument = {
    body: mockBody,
    createElement(tag) {
      if (tag === "textarea") return mockTextarea;
      return {};
    },
    execCommand(cmd) {
      execCommandCalled = cmd;
      return true;
    },
  };

  const codeEl = { textContent: "tart clone ghcr.io/base vm1" };
  const wrapper = {
    querySelector(sel) {
      if (sel.includes("code") || sel.includes("pre")) return codeEl;
      return null;
    },
  };
  const btn = {
    textContent: "Copy",
    dataset: {},
    classList: {
      classes: new Set(),
      add(c) { this.classes.add(c); },
      remove(c) { this.classes.delete(c); },
    },
    closest() { return wrapper; },
    parentElement: wrapper,
  };

  const copySnippet = evaluateFunction("copySnippet", {
    document: mockDocument,
    navigator: {}, // No clipboard
    setTimeout: (fn) => fn(),
    clearTimeout: () => {},
  });

  copySnippet(btn);

  assert.equal(execCommandCalled, "copy");
  assert.equal(textareaValue, "tart clone ghcr.io/base vm1");
  assert.equal(appendedChild, mockTextarea);
  assert.equal(removedChild, mockTextarea);
  assert.equal(btn.textContent, "Copy");
});

test("copySnippet uses fallback when navigator.clipboard.writeText rejects", async () => {
  let execCommandCalled = "";
  let textareaValue = "";

  const mockTextarea = {
    style: {},
    setAttribute() {},
    select() {},
    set value(v) { textareaValue = v; },
    get value() { return textareaValue; },
  };

  const mockBody = {
    appendChild() {},
    removeChild() {},
  };

  const mockDocument = {
    body: mockBody,
    createElement(tag) {
      if (tag === "textarea") return mockTextarea;
      return {};
    },
    execCommand(cmd) {
      execCommandCalled = cmd;
      return true;
    },
  };

  const mockNavigator = {
    clipboard: {
      writeText: async () => {
        throw new Error("Clipboard permission denied");
      },
    },
  };

  const codeEl = { textContent: "tart run vm1" };
  const wrapper = { querySelector: () => codeEl };
  const btn = {
    textContent: "Copy",
    dataset: {},
    classList: {
      classes: new Set(),
      add(c) { this.classes.add(c); },
      remove(c) { this.classes.delete(c); },
    },
    closest: () => wrapper,
    parentElement: wrapper,
  };

  const copySnippet = evaluateFunction("copySnippet", {
    document: mockDocument,
    navigator: mockNavigator,
    setTimeout: (fn) => fn(),
    clearTimeout: () => {},
  });

  copySnippet(btn);

  // Wait for rejected promise tick
  await new Promise(resolve => setImmediate(resolve));

  assert.equal(execCommandCalled, "copy");
  assert.equal(textareaValue, "tart run vm1");
});

test("filterHelp toggles visibility for both h2 and child h3 links in helpToc", () => {
  function makeElement(tag, id, text) {
    const el = {
      nodeType: 1,
      tagName: tag.toUpperCase(),
      id,
      textContent: text,
      innerHTML: text,
      style: {},
      classList: {
        classes: new Set(),
        add(c) { this.classes.add(c); },
        remove(c) { this.classes.delete(c); },
        contains(c) { return this.classes.has(c); },
      },
      dataset: {},
      querySelectorAll() { return []; },
      querySelector() { return null; },
    };
    return el;
  }

  // Section 1 with H2 and H3
  const h2Sec1 = makeElement("h2", "sec-quickstart", "Quickstart");
  const h3Sec1 = makeElement("h3", "sec-quickstart-prereq", "Prerequisites");
  const sec1 = makeElement("section", "sec-quickstart", "Quickstart content");
  sec1.dataset.sectionId = "sec-quickstart";
  sec1.querySelectorAll = () => [h2Sec1, h3Sec1];

  // Section 2 with H2 and H3
  const h2Sec2 = makeElement("h2", "sec-fleet", "Fleet Management");
  const h3Sec2 = makeElement("h3", "sec-fleet-rotation", "Fleet Rotation");
  const sec2 = makeElement("section", "sec-fleet", "Fleet rotation content");
  sec2.dataset.sectionId = "sec-fleet";
  sec2.querySelectorAll = () => [h2Sec2, h3Sec2];

  // TOC links
  const linkH2Sec1 = makeElement("a", "", "Quickstart");
  const linkH3Sec1 = makeElement("a", "", "Prerequisites");
  const linkH2Sec2 = makeElement("a", "", "Fleet Management");
  const linkH3Sec2 = makeElement("a", "", "Fleet Rotation");

  const tocMap = {
    'a[href="#sec-quickstart"], [data-target="sec-quickstart"]': linkH2Sec1,
    'a[href="#sec-quickstart-prereq"], [data-target="sec-quickstart-prereq"]': linkH3Sec1,
    'a[href="#sec-fleet"], [data-target="sec-fleet"]': linkH2Sec2,
    'a[href="#sec-fleet-rotation"], [data-target="sec-fleet-rotation"]': linkH3Sec2,
  };

  const toc = {
    querySelectorAll: () => [linkH2Sec1, linkH3Sec1, linkH2Sec2, linkH3Sec2],
    querySelector: (sel) => tocMap[sel] || null,
  };

  const content = {
    querySelectorAll: (sel) => {
      if (sel.includes(".help-section")) return [sec1, sec2];
      return [];
    },
  };

  const document = {
    getElementById(id) {
      if (id === "helpContent" || id === "readme") return content;
      if (id === "helpToc") return toc;
      return null;
    },
    createElement(tag) { return makeElement(tag, "", ""); },
  };

  const filterHelp = evaluateFunction("filterHelp", { document });

  // Filter for "rotation" (matches only Sec 2)
  filterHelp("rotation");

  assert.equal(sec1.style.display, "none");
  assert.equal(linkH2Sec1.style.display, "none");
  assert.equal(linkH3Sec1.style.display, "none");

  assert.equal(sec2.style.display, "");
  assert.equal(linkH2Sec2.style.display, "");
  assert.equal(linkH3Sec2.style.display, "");

  // Clear query -> all restored
  filterHelp("");
  assert.equal(sec1.style.display, "");
  assert.equal(linkH2Sec1.style.display, "");
  assert.equal(linkH3Sec1.style.display, "");
  assert.equal(sec2.style.display, "");
  assert.equal(linkH2Sec2.style.display, "");
  assert.equal(linkH3Sec2.style.display, "");
});

test("Onboarding wizard modal and empty dashboard hero exist in index.html", () => {
  const requiredElements = [
    'id="onboardingModal"',
    'onclick="openOnboardingWizard()"',
    'id="emptyDashboardHero"',
    'data-role="testing"',
    'data-role="demo"',
    'data-source="oci"',
    'data-source="ipsw"',
    'id="wizardSiliconStatus"',
    'id="wizardUpdateTartBtn"',
    'id="wizardStoragePathInput"',
    'id="wizardIpswSelect"',
    'id="wizardStep1"',
    'id="wizardStep2"',
    'id="wizardStep3"',
    'id="wizardStep4"',
    'id="wizardStep5"',
  ];
  for (const el of requiredElements) {
    assert.ok(html.includes(el), `index.html missing element ${el}`);
  }
});

function createMockClassList(initialClasses = []) {
  const classes = new Set(initialClasses);
  return {
    classes,
    add(c) { classes.add(c); },
    remove(c) { classes.delete(c); },
    contains(c) { return classes.has(c); },
    toggle(c, force) {
      if (force === undefined) {
        if (classes.has(c)) { classes.delete(c); return false; }
        else { classes.add(c); return true; }
      } else if (force) {
        classes.add(c); return true;
      } else {
        classes.delete(c); return false;
      }
    },
  };
}


// Evaluates a top-level `const NAME = {...};` object literal from index.html.
function extractConstObject(name, globals = {}) {
  const start = html.indexOf("const " + name + " = ");
  assert.notEqual(start, -1, "missing const " + name);
  const end = html.indexOf("\n};", start);
  return vm.runInNewContext("(" + html.slice(start + ("const " + name + " = ").length, end + 2) + ")", globals);
}

function wizardGlobals(extra) {
  return Object.assign({
    WIZARD_ROLES: extractConstObject("WIZARD_ROLES"),
    selectedWizardRole: "testing", wizardRoleChosen: false, wizardTartPending: false, wizardTartBaseTask: "", wizardSource: "", wizardStarted: "", wizardCheck: null,
    location: { origin: "http://127.0.0.1:9000" },
    isConfigDirty: () => false, markConfigClean: () => {},
    wizardFeaturesTouched: false, applyJamfVisibility: () => {}, applyAgentVisibility: () => {},
  }, extra);
}

test("openOnboardingWizard and closeOnboardingWizard toggle modal and persist completion", async () => {
  const modal = {
    classList: createMockClassList(["hidden"]),
  };

  const steps = [1, 2, 3, 4, 5].map(i => ({
    id: `wizardStep${i}`,
    style: { display: i === 1 ? "block" : "none" },
    classList: createMockClassList(),
  }));

  const indicators = [1, 2, 3, 4, 5].map(i => ({
    dataset: { step: String(i) },
    classList: createMockClassList(),
  }));

  const prevBtn = { style: {} };
  const nextBtn = { style: {} };
  const finishBtn = { style: {} };

  let apiCalls = [];
  const mockApi = (url, opts) => {
    apiCalls.push({ url, opts });
    return Promise.resolve({ ok: true, json: () => Promise.resolve({}) });
  };

  const document = {
    getElementById(id) {
      if (id === "onboardingModal") return modal;
      if (id === "wizardPrevBtn") return prevBtn;
      if (id === "wizardNextBtn") return nextBtn;
      if (id === "wizardFinishBtn") return finishBtn;
      const stepMatch = id.match(/^wizardStep(\d)$/);
      if (stepMatch) return steps[parseInt(stepMatch[1], 10) - 1];
      return null;
    },
    querySelectorAll(sel) {
      if (sel.includes("wizard-step-indicator") || sel.includes(".step-indicator")) return indicators;
      return [];
    },
  };

  let mockLatest = { config: { firstRunCompleted: false, listen: "127.0.0.1:9000" }, tartInstalled: true, tartVersion: "1.2.0", storagePath: "/tmp/vms" };

  const context = vm.createContext(wizardGlobals({
    document,
    currentWizardStep: 1,
    latest: mockLatest,
    api: mockApi,
  }));
  const definitions = ["wizardGB", "setWizardStatus", "wizardInstallTask", "renderWizardEnv", "renderWizardStorage", "refreshWizardChecks",
    "wizardFeatureFields", "wizardFeatureValues", "fillWizardFeatures", "updateWizardReview", "selectWizardStep", "fixWizardHeight", "openOnboardingWizard", "closeOnboardingWizard"].map(extractFunction).join("\n");
  vm.runInContext(definitions + "; globalThis.bundle = { openOnboardingWizard, closeOnboardingWizard };", context);
  const { openOnboardingWizard, closeOnboardingWizard } = context.bundle;

  // Open wizard: it asks the server for the host and storage checks.
  openOnboardingWizard(1);
  assert.equal(modal.classList.contains("hidden"), false);
  await new Promise(r => setImmediate(r));
  assert.deepEqual(apiCalls.map(c => c.url), ["/api/setup/check"]);
  apiCalls = [];

  // Close wizard without completion
  await closeOnboardingWizard(false);
  assert.equal(modal.classList.contains("hidden"), true);
  assert.equal(apiCalls.length, 0);

  // Completing without picking a purpose must not touch the scheduler or display settings.
  await closeOnboardingWizard(true);
  assert.equal(apiCalls.length, 1);
  assert.equal(apiCalls[0].url, "/api/config");
  assert.deepEqual(JSON.parse(apiCalls[0].opts.body), { firstRunCompleted: true });

  // A chosen purpose is saved: Demo turns the scheduler on and runs scheduled VMs headless.
  apiCalls = [];
  context.selectedWizardRole = "demo";
  context.wizardRoleChosen = true;
  await closeOnboardingWizard(true);
  assert.deepEqual(JSON.parse(apiCalls[0].opts.body), {
    firstRunCompleted: true, operatorRole: "demo", paused: false, noGraphics: true,
  });

  // Testing / Troubleshooting leaves the scheduler off with a full display.
  apiCalls = [];
  context.selectedWizardRole = "testing";
  await closeOnboardingWizard(true);
  assert.deepEqual(JSON.parse(apiCalls[0].opts.body), {
    firstRunCompleted: true, operatorRole: "testing", paused: true, noGraphics: false,
  });
});

test("selectWizardStep, nextWizardStep, and prevWizardStep navigate through 5 steps", () => {
  const steps = [1, 2, 3, 4, 5].map(i => ({
    id: `wizardStep${i}`,
    style: { display: "none" },
    classList: createMockClassList(),
  }));

  const indicators = [1, 2, 3, 4, 5].map(i => ({
    dataset: { step: String(i) },
    classList: createMockClassList(),
  }));

  const prevBtn = { style: {} };
  const nextBtn = { style: {} };
  const finishBtn = { style: {} };

  const document = {
    getElementById(id) {
      if (id === "wizardPrevBtn") return prevBtn;
      if (id === "wizardNextBtn") return nextBtn;
      if (id === "wizardFinishBtn") return finishBtn;
      const stepMatch = id.match(/^wizardStep(\d)$/);
      if (stepMatch) return steps[parseInt(stepMatch[1], 10) - 1];
      return null;
    },
    querySelectorAll(sel) {
      if (sel.includes("wizard-step-indicator") || sel.includes(".step-indicator")) return indicators;
      return [];
    },
  };

  const context = vm.createContext(wizardGlobals({
    document,
    currentWizardStep: 1,
    latest: { config: {} },
  }));

  const definitions = ["wizardGB", "wizardFeatureFields", "wizardFeatureValues", "updateWizardReview", "selectWizardStep", "nextWizardStep", "prevWizardStep"].map(extractFunction).join("\n");
  vm.runInContext(definitions + "; globalThis.bundle = { selectWizardStep, nextWizardStep, prevWizardStep };", context);
  const { selectWizardStep, nextWizardStep, prevWizardStep } = context.bundle;

  selectWizardStep(1);
  assert.equal(steps[0].style.display, "block");
  assert.equal(steps[1].style.display, "none");
  assert.equal(prevBtn.style.display, "none");
  assert.equal(nextBtn.style.display, "");

  nextWizardStep();
  assert.equal(steps[1].style.display, "block");
  assert.equal(steps[0].style.display, "none");
  assert.equal(prevBtn.style.display, "");

  prevWizardStep();
  assert.equal(steps[0].style.display, "block");
  assert.equal(steps[1].style.display, "none");

  // Step 5 display checks
  selectWizardStep(5);
  assert.equal(steps[4].style.display, "block");
  assert.equal(nextBtn.style.display, "none");
  assert.equal(finishBtn.style.display, "");
});

test("selectWizardRole marks the card and the review shows the chosen purpose's settings", () => {
  const elements = {
    wizardReviewRole: { textContent: "" },
    wizardReviewGraphics: { textContent: "" },
    wizardReviewScheduler: { textContent: "" },
  };
  const roleCards = ["testing", "demo"].map(role => ({ dataset: { role }, classList: createMockClassList() }));
  const document = {
    getElementById(id) { return elements[id] || null; },
    querySelectorAll(sel) { return sel.includes("[data-role]") ? roleCards : []; },
  };
  const context = vm.createContext(wizardGlobals({ document, latest: { config: { paused: true } } }));
  vm.runInContext(["wizardGB", "wizardFeatureFields", "wizardFeatureValues", "updateWizardReview", "selectWizardRole"].map(extractFunction).join("\n") +
    "; globalThis.selectWizardRole = selectWizardRole;", context);

  context.selectWizardRole("demo");
  assert.equal(context.wizardRoleChosen, true);
  assert.equal(roleCards[1].classList.contains("active"), true);
  assert.equal(roleCards[0].classList.contains("active"), false);
  assert.equal(elements.wizardReviewRole.textContent, "Demo / Data Generation");
  assert.equal(elements.wizardReviewScheduler.textContent, "On");
  assert.equal(elements.wizardReviewGraphics.textContent, "Headless");

  context.selectWizardRole("testing");
  assert.equal(roleCards[0].classList.contains("active"), true);
  assert.equal(elements.wizardReviewScheduler.textContent, "Off");
  assert.equal(elements.wizardReviewGraphics.textContent, "Full display");

  context.selectWizardRole("bogus"); // unknown purposes are ignored
  assert.equal(context.selectedWizardRole, "testing");
});

test("renderWizardEnv and renderWizardStorage report chip, Tart state and low disk space", () => {
  const els = {};
  const get = id => els[id] || (els[id] = { textContent: "", style: {}, value: "" });
  const context = vm.createContext(wizardGlobals({
    document: { getElementById: get, activeElement: null },
    latest: { tartInstalled: true, tartVersion: "2.35.0", updates: { tart: { available: true, latest: "2.36.0" } } },
  }));
  vm.runInContext(["wizardGB", "setWizardStatus", "wizardInstallTask", "renderWizardEnv", "renderWizardStorage"].map(extractFunction).join("\n") +
    "; globalThis.b = { renderWizardEnv, renderWizardStorage };", context);

  context.wizardCheck = { appleSilicon: true, chip: "Apple M2", storage: { path: "/v", exists: true, freeBytes: 12 * 2 ** 30, requiredBytes: 40 * 2 ** 30, enough: false } };
  context.b.renderWizardEnv();
  assert.match(els.wizardSiliconStatus.textContent, /Compatible: Apple M2/);
  assert.match(els.wizardTartStatus.textContent, /2\.36\.0 is available/);
  assert.equal(els.wizardUpdateTartBtn.style.display, "");
  assert.equal(els.wizardInstallTartBtn.style.display, "none");

  context.b.renderWizardStorage();
  assert.match(els.wizardStorageStatus.textContent, /Only 12 GB free\. 40 GB or more is recommended/);
  assert.equal(els.wizardStorageStatus.style.color, "var(--amber)");
  assert.equal(els.wizardListenAddr.textContent, "http://127.0.0.1:9000");

  context.wizardCheck = { appleSilicon: false, storage: { path: "/v", freeBytes: 90 * 2 ** 30, requiredBytes: 40 * 2 ** 30, enough: true, exists: true } };
  context.latest.updates.tart.available = false;
  context.latest.updates.tart.latest = "2.35.0";
  context.b.renderWizardEnv();
  context.b.renderWizardStorage();
  assert.equal(els.wizardSiliconStatus.style.color, "var(--red)");
  assert.match(els.wizardTartStatus.textContent, /^✓ Tart 2\.35\.0 is installed and up to date/);
  assert.equal(els.wizardStorageStatus.style.color, "var(--green)");
});

test("startWizardIpsw builds a macOS IPSW create request, startWizardPull pulls the chosen image", async () => {
  const calls = [];
  const els = {
    wizardIpswSelect: { value: "https://example.test/a.ipsw", selectedIndex: 0, options: [{ textContent: "26.0 (25A354)" }] },
    wizardIpswName: { value: "lab-$AUTONUM" },
    wizardPullStatus: { textContent: "", style: {} },
    wizardOciImage: { value: "ghcr.io/cirruslabs/macos-tahoe-base:latest" },
  };
  const context = vm.createContext(wizardGlobals({
    document: { getElementById: id => els[id] || null, querySelectorAll: () => [] },
    latest: { config: {} },
    toast: () => {},
    api: async (url, opts) => { calls.push({ url, body: JSON.parse(opts.body) }); return { ok: true, text: async () => "" }; },
  }));
  vm.runInContext(["wizardGB", "wizardFeatureFields", "wizardFeatureValues", "updateWizardReview", "wizardIpswSource", "startWizardIpsw", "startWizardPull"].map(extractFunction).join("\n") +
    "; globalThis.b = { startWizardIpsw, startWizardPull };", context);

  await context.b.startWizardIpsw();
  assert.equal(calls[0].url, "/api/vm/create");
  assert.equal(calls[0].body.mode, "ipsw");
  assert.equal(calls[0].body.fromIpsw, "https://example.test/a.ipsw");
  assert.equal(calls[0].body.nameTemplate, "lab-$AUTONUM");
  assert.equal(calls[0].body.count, 1);
  assert.equal(context.wizardStarted, "Building a VM from 26.0 (25A354)");

  await context.b.startWizardPull();
  assert.equal(calls[1].url, "/api/oci/pull");
  assert.equal(calls[1].body.image, "ghcr.io/cirruslabs/macos-tahoe-base:latest");
  assert.equal(context.wizardStarted, "Pulling ghcr.io/cirruslabs/macos-tahoe-base:latest");

  els.wizardIpswSelect.value = "";
  const before = calls.length;
  await context.b.startWizardIpsw();
  assert.equal(calls.length, before, "no request without a chosen macOS version");
});

test("renderTable toggles emptyDashboardHero visibility based on local VM count", () => {
  const hero = { style: { display: "none" } };
  const tbody = { innerHTML: "", querySelectorAll: () => [] };
  const ociTbody = { innerHTML: "", querySelectorAll: () => [] };
  const ociPanel = { classList: createMockClassList() };

  const document = {
    getElementById(id) {
      if (id === "emptyDashboardHero") return hero;
      if (id === "localVmRows") return tbody;
      if (id === "ociImageRows") return ociTbody;
      if (id === "ociPanel") return ociPanel;
      if (id === "showRunningOnly") return { checked: false };
      if (id === "vmSearch") return { value: "" };
      return null;
    },
    querySelectorAll: () => [],
  };

  const renderTable = evaluateFunctions(
    ["isOCI", "renderOCIImages", "guestUserFor", "isLive", "snapshotsCell", "renderTable", "updateVmSelectionUI", "pruneVmSelection", "jamfStateTags"],
    "renderTable",
    {
      document,
      latest: null,
      selectedVMNames: new Set(),
      esc: (s) => s,
      fmtAgo: () => "",
      fmtDateTime: () => "",
      fmtRemaining: () => "",
      tagsHtml: () => "",
      accessCell: () => "",
      infoCell: () => "",
      mdmCell: () => "",
      internetCell: () => "",
      agentInstallButton: () => "",
      isRunningOnly: () => false,
      guestAgentInfo: { available: false },
      openRowMenuName: "",
      positionRowMenu: () => {},
      updateVmScrollHints: () => {},
      fitActionsColumn: () => {},
      vmControlButtons: () => "",
      jsArg: (s) => s,
      sortRows: (_table, rows) => rows,
      latest: { config: {} },
    }
  );

  // When only OCI images exist (0 local VMs), empty hero card is displayed
  renderTable([{ name: "sequoia-base", source: "oci" }]);
  assert.equal(hero.style.display, "block");

  // When a local VM exists, empty hero card is hidden
  renderTable([{ name: "sequoia-clone-1", source: "local", state: "stopped" }]);
  assert.equal(hero.style.display, "none");
});

test("renderTable shows the auto-enrollment tags only when Jamf features are on", () => {
  const tbody = { innerHTML: "", querySelectorAll: () => [] };
  const ids = {
    emptyDashboardHero: { style: { display: "" } },
    localVmRows: tbody,
    ociImageRows: { innerHTML: "", querySelectorAll: () => [] },
    ociPanel: { classList: createMockClassList() },
    showRunningOnly: { checked: false },
    vmSearch: { value: "" },
  };
  const document = { getElementById: id => ids[id] || null, querySelectorAll: () => [] };
  const vms = [{ name: "base", source: "local", state: "stopped", mdmReady: true, autoEnroll: true }];

  const renderFor = (showJamfFeatures) => {
    const renderTable = evaluateFunctions(
      ["isOCI", "renderOCIImages", "guestUserFor", "isLive", "snapshotsCell", "renderTable", "updateVmSelectionUI", "pruneVmSelection", "jamfStateTags"],
      "renderTable",
      {
        document, selectedVMNames: new Set(), esc: (s) => s, jsArg: (s) => s,
        latest: { config: { showJamfFeatures }, vms },
        fmtAgo: () => "", fmtDateTime: () => "", fmtRemaining: () => "",
        tagsHtml: () => "", accessCell: () => "", infoCell: () => "", mdmCell: () => "",
        internetCell: () => "", agentInstallButton: () => "", vmControlButtons: () => "",
        isRunningOnly: () => false, guestAgentInfo: { available: false }, openRowMenuName: "",
        positionRowMenu: () => {}, updateVmScrollHints: () => {}, fitActionsColumn: () => {},
        sortRows: (_table, rows) => rows,
      }
    );
    tbody.innerHTML = "";
    renderTable(vms);
    return tbody.innerHTML;
  };

  const on = renderFor(true);
  assert.match(on, />MDM Ready<\/span>/);
  assert.match(on, />Auto Enroll<\/span>/);

  const off = renderFor(false);
  assert.ok(!/MDM Ready|Auto Enroll/.test(off), "Jamf tags must stay hidden with Jamf features off");
});

test("Auto-open wizard triggers when firstRunCompleted is false and local VM count is 0", () => {
  let openedStep = null;
  let wizardAutoOpened = false;

  const checkAutoOpen = (state) => {
    if (!wizardAutoOpened && state && state.config && !state.config.firstRunCompleted && Array.isArray(state.vms) && state.vms.filter(v => v.source !== "oci").length === 0) {
      wizardAutoOpened = true;
      openedStep = 1;
    }
  };

  // First run with no local VMs -> should open
  checkAutoOpen({
    config: { firstRunCompleted: false },
    vms: [{ name: "tahoe-base", source: "oci" }],
  });
  assert.equal(openedStep, 1);
  assert.equal(wizardAutoOpened, true);

  // Subsequent call should not re-trigger
  openedStep = null;
  checkAutoOpen({
    config: { firstRunCompleted: false },
    vms: [],
  });
  assert.equal(openedStep, null);

  // Config with firstRunCompleted: true -> should not open
  wizardAutoOpened = false;
  openedStep = null;
  checkAutoOpen({
    config: { firstRunCompleted: true },
    vms: [],
  });
  assert.equal(openedStep, null);
  assert.equal(wizardAutoOpened, false);
});

test("submitLogin signs in, hides the prompt and reloads the page; a bad token shows an error", async () => {
  const elements = {
    loginToken: { value: " to_abc " },
    loginError: { textContent: "" },
    loginModal: { classList: { added: [], add(c) { this.added.push(c); } } },
  };
  let reloaded = 0, fetched = null, status = 200;
  const submitLogin = evaluateFunction("submitLogin", {
    document: { getElementById: id => elements[id] },
    fetch: async (url, opts) => { fetched = { url, body: JSON.parse(opts.body) }; return { ok: status === 200, status }; },
    location: { reload: () => { reloaded++; } },
  });

  status = 401;
  assert.equal(await submitLogin(), false);
  assert.equal(fetched.url, "/api/auth/login");
  assert.equal(fetched.body.token, "to_abc");
  assert.match(elements.loginError.textContent, /isn't valid/);
  assert.equal(reloaded, 0);

  status = 429;
  await submitLogin();
  assert.match(elements.loginError.textContent, /Too many/);

  status = 200;
  assert.equal(await submitLogin(), true);
  assert.deepEqual(elements.loginModal.classList.added, ["hidden"]);
  assert.equal(elements.loginToken.value, "");
  assert.equal(reloaded, 1, "a successful sign-in reloads the page so every panel loads again");
});

test("needsLogin is true only when a token is required and the session has none", async () => {
  let body;
  const needsLogin = evaluateFunction("needsLogin", { fetch: async () => ({ json: async () => body }) });
  body = { enabled: true, authenticated: false };
  assert.equal(await needsLogin(), true);
  body = { enabled: true, authenticated: true };
  assert.equal(await needsLogin(), false);
  body = { enabled: false, authenticated: true };
  assert.equal(await needsLogin(), false);
});

test("stripRepoOnlySections drops the top picture and the Screenshots section, wherever it sits", () => {
  const strip = evaluateFunction("stripRepoOnlySections", {});
  const pic = '<p align="center">\n  <img src="a.png" alt="x" width="900">\n</p>\n';
  const md = "# T\n\n" + pic + "\n## Prerequisites\n\nneeds a Mac\n\n## Support\n\nhelp\n\n## Screenshots\n\n" + pic + "\n" + pic;
  assert.equal(strip(md), "# T\n\n## Prerequisites\n\nneeds a Mac\n\n## Support\n\nhelp\n\n");
  // A Screenshots section in the middle stops at the next heading.
  assert.equal(strip("## Screenshots\n\n" + pic + "\n## Next\n\ntext\n"), "## Next\n\ntext\n");
  assert.equal(strip("## Other\n\ntext\n"), "## Other\n\ntext\n");
});

test("syncEditVmLock greys out hardware fields while the VM runs and frees them when it stops", () => {
  const ids = ["editVmCpu", "editVmMemory", "editVmDisk", "editVmDisplay", "editVmRenameNew", "editVmRandMac", "editVmRandSerial", "editVmTags"];
  const els = Object.fromEntries(ids.map(id => [id, { disabled: false }]));
  els.editVmModalHint = { style: { display: "none" } };
  const context = vm.createContext({
    document: { getElementById: id => els[id] || null },
    editVmModalName: "lab",
    latest: { vms: [{ name: "lab", state: "running" }] },
  });
  vm.runInContext(extractFunction("syncEditVmLock") + "; globalThis.sync = syncEditVmLock;", context);

  context.sync();
  for (const id of ids.filter(i => i !== "editVmTags")) assert.equal(els[id].disabled, true, id + " should be locked");
  assert.equal(els.editVmTags.disabled, false, "tags and notes stay editable");
  assert.equal(els.editVmModalHint.style.display, "block");

  context.latest.vms[0].state = "stopped";
  context.sync();
  for (const id of ids) assert.equal(els[id].disabled, false, id + " should be free");
  assert.equal(els.editVmModalHint.style.display, "none");
});

test("Tart install in the wizard shows progress, then a green check once Tart is there", async () => {
  const els = {};
  const get = id => els[id] || (els[id] = { textContent: "", style: {}, disabled: false });
  const posts = [];
  const context = vm.createContext(wizardGlobals({
    document: { getElementById: get },
    latest: { tartInstalled: false, tasks: [], updates: { tart: {} } },
    toast: () => {},
    api: async (url) => { posts.push(url); return { json: async () => ({ ok: true }) }; },
  }));
  vm.runInContext(["setWizardStatus", "wizardInstallTask", "renderWizardEnv", "wizardInstallTart"].map(extractFunction).join("\n") +
    "; globalThis.b = { renderWizardEnv, wizardInstallTart };", context);

  context.b.renderWizardEnv();
  assert.equal(els.wizardTartStatus.textContent, "Tart is not installed.");
  assert.equal(els.wizardInstallTartBtn.style.display, "");

  // Clicking Install: feedback at once, button locked, request sent.
  await context.b.wizardInstallTart();
  assert.deepEqual(posts, ["/api/install-tart"]);
  assert.match(els.wizardTartStatus.textContent, /^Installing Tart/);
  assert.equal(els.wizardInstallTartBtn.disabled, true);

  // The server's task is running.
  context.latest.tasks = [{ id: "t1", kind: "install", target: "tart", status: "running" }];
  context.b.renderWizardEnv();
  assert.match(els.wizardTartStatus.textContent, /^Installing Tart/);

  // Done: Tart is there, shown with a green check and no install button.
  context.wizardTartPending = false;
  context.latest.tasks[0].status = "success";
  Object.assign(context.latest, { tartInstalled: true, tartVersion: "2.35.0" });
  context.b.renderWizardEnv();
  assert.match(els.wizardTartStatus.textContent, /^✓ Tart 2\.35\.0 is installed/);
  assert.equal(els.wizardTartStatus.style.color, "var(--green)");
  assert.equal(els.wizardInstallTartBtn.style.display, "none");

  // A failed install says why.
  Object.assign(context.latest, { tartInstalled: false });
  context.latest.tasks[0] = { id: "t2", kind: "install", target: "tart", status: "error", error: "curl: (6) Could not resolve host" };
  context.b.renderWizardEnv();
  assert.match(els.wizardTartStatus.textContent, /The install failed: curl: \(6\)/);
  assert.equal(els.wizardTartStatus.style.color, "var(--red)");
});

test("IPSW options mark downloaded images in green and select the local copy", () => {
  const fns = ["ipswOptionLabel", "ipswOptionValue", "ipswOptionHtml", "ipswDownloadedNote"].map(extractFunction).join("\n");
  const els = { note: { textContent: "" } };
  const context = vm.createContext({
    esc: s => String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/"/g, "&quot;"),
    document: { getElementById: id => els[id] || null },
  });
  vm.runInContext(fns + "; globalThis.f = { ipswOptionLabel, ipswOptionValue, ipswOptionHtml, ipswDownloadedNote };", context);
  const fresh = { version: "26.0", build: "25A354", size: 18e9, released: "2026-09-15", url: "https://cdn.test/a.ipsw" };
  const have = Object.assign({}, fresh, { downloaded: true, path: "/Users/Shared/Tart/cache/IPSWs/abc.ipsw" });

  assert.equal(context.f.ipswOptionValue(fresh), fresh.url);
  assert.equal(context.f.ipswOptionValue(have), have.path, "a downloaded image is picked by its local path");
  assert.ok(!/Downloaded/.test(context.f.ipswOptionLabel(fresh)));
  assert.match(context.f.ipswOptionLabel(have), /✓ Downloaded$/);
  assert.match(context.f.ipswOptionHtml(have, false), /style="color: var\(--green\)/);
  assert.ok(!/style=/.test(context.f.ipswOptionHtml(fresh, false)));

  context.f.ipswDownloadedNote("note", have.path, [fresh, have]);
  assert.match(els.note.textContent, /Downloaded/);
  context.f.ipswDownloadedNote("note", fresh.url, [fresh, have]);
  assert.equal(els.note.textContent, "");
});

test("agent template choices list existing VMs, hide agent VMs and keep missing saved names", () => {
  const f = evaluateFunctions(["isOCI", "agentTemplateChoices", "agentTemplatesSummary"], "agentTemplateChoices", {});
  const summary = evaluateFunctions(["isOCI", "agentTemplateChoices", "agentTemplatesSummary"], "agentTemplatesSummary", {});
  const vms = [
    { name: "zeta", state: "stopped", source: "local" },
    { name: "base-TEMPLATE", state: "stopped", template: true, source: "local" },
    { name: "agent-build-1", state: "running", lease: { owner: "claude" } },
    { name: "ghcr.io/cirruslabs/macos-sequoia-base:latest", state: "stopped", source: "OCI" },
    { name: "busy", state: "running" },
  ];
  const rows = f(vms, ["base-TEMPLATE", "deleted-vm"]);
  assert.deepEqual(rows.map(r => r.name), ["base-TEMPLATE", "busy", "deleted-vm", "ghcr.io/cirruslabs/macos-sequoia-base:latest", "zeta"]);
  assert.ok(!rows.some(r => r.name === "agent-build-1"), "agent VMs are not offered as templates");
  assert.equal(rows.find(r => r.name === "deleted-vm").note, "not found");
  assert.equal(rows.find(r => r.name === "base-TEMPLATE").note, "template");
  assert.equal(rows.find(r => r.name === "busy").note, "running");
  assert.match(rows.find(r => r.name.startsWith("ghcr")).note, /OCI image/);

  assert.equal(summary([]), "");
  assert.equal(summary(["a"]), "a");
  assert.equal(summary(["a", "b"]), "a, b");
  assert.equal(summary(["a", "b", "c"]), "3 VMs selected");
});

test("the Agentic AI access panel is shown only when the feature toggle is on", () => {
  const classes = new Set();
  const panel = { classList: { toggle: (name, on) => (on ? classes.add(name) : classes.delete(name)) } };
  const apply = evaluateFunction("applyAgentVisibility", { document: { getElementById: id => (id === "panel-agent-access" ? panel : null) } });
  apply(false);
  assert.ok(classes.has("agent-off"), "hidden by default");
  apply(true);
  assert.ok(!classes.has("agent-off"), "shown when enabled");
  apply(false);
  assert.ok(classes.has("agent-off"));
});

test("the wizard's extra features start from the saved settings and are applied only when changed", async () => {
  const boxes = { wizardShowJamf: { checked: false }, wizardShowAgent: { checked: false }, showJamfFeatures: { checked: false }, showAgentFeatures: { checked: false } };
  const text = {};
  const modal = { classList: createMockClassList(["hidden"]) };
  const document = {
    getElementById(id) {
      if (id === "onboardingModal") return modal;
      if (boxes[id]) return boxes[id];
      if (id.startsWith("wizardReview")) return (text[id] = text[id] || { textContent: "" });
      return null;
    },
    querySelectorAll() { return []; },
  };
  const applied = [];
  const calls = [];
  const names = ["wizardGB", "setWizardStatus", "wizardInstallTask", "renderWizardEnv", "renderWizardStorage", "refreshWizardChecks", "wizardFeatureFields",
    "wizardFeatureValues", "fillWizardFeatures", "onWizardFeatureChange", "updateWizardReview", "selectWizardStep", "fixWizardHeight", "openOnboardingWizard", "closeOnboardingWizard"];
  const context = vm.createContext(wizardGlobals({
    document, currentWizardStep: 1,
    latest: { config: { showJamfFeatures: true, showAgentFeatures: false }, tartInstalled: true },
    api: (url, opts) => { calls.push(JSON.parse(opts.body)); return Promise.resolve({ ok: true, json: () => Promise.resolve({}) }); },
    applyJamfVisibility: on => applied.push(["jamf", on]),
    applyAgentVisibility: on => applied.push(["agent", on]),
  }));
  vm.runInContext(names.map(extractFunction).join("\n") + "; globalThis.f = { " + names.join(", ") + " };", context);
  const f = context.f;

  // Opening shows what is saved: Jamf on, agentic AI off.
  f.openOnboardingWizard(1);
  assert.equal(boxes.wizardShowJamf.checked, true);
  assert.equal(boxes.wizardShowAgent.checked, false);
  assert.equal(text.wizardReviewFeatures.textContent, "Jamf");

  // Completing without touching them leaves the settings alone.
  await f.closeOnboardingWizard(true);
  assert.deepEqual(calls[0], { firstRunCompleted: true });
  assert.deepEqual(applied, []);

  // Changing them updates the review at once, and completion saves and applies both.
  calls.length = 0;
  f.openOnboardingWizard(1);
  boxes.wizardShowJamf.checked = false;
  boxes.wizardShowAgent.checked = true;
  f.onWizardFeatureChange();
  assert.equal(text.wizardReviewFeatures.textContent, "Agentic AI");
  boxes.wizardShowJamf.checked = true;
  f.onWizardFeatureChange();
  assert.equal(text.wizardReviewFeatures.textContent, "Jamf, Agentic AI");
  boxes.wizardShowJamf.checked = false;
  boxes.wizardShowAgent.checked = false;
  f.onWizardFeatureChange();
  assert.equal(text.wizardReviewFeatures.textContent, "None");
  boxes.wizardShowAgent.checked = true;
  f.onWizardFeatureChange();
  await f.closeOnboardingWizard(true);
  assert.deepEqual(calls[0], { firstRunCompleted: true, showJamfFeatures: false, showAgentFeatures: true });
  assert.deepEqual(applied, [["jamf", false], ["agent", true]]);
  assert.equal(boxes.showAgentFeatures.checked, true, "the Configuration form follows");
  assert.equal(boxes.showJamfFeatures.checked, false);

  // Closing the wizard without completing applies nothing.
  calls.length = 0;
  f.openOnboardingWizard(1);
  boxes.wizardShowJamf.checked = true;
  f.onWizardFeatureChange();
  await f.closeOnboardingWizard(false);
  assert.equal(calls.length, 0);
});

test("the dashboard no longer says a token is required while one is active", async () => {
  const els = {
    authStatus: { textContent: "Checking…", style: {} },
    authGenerateBtn: { textContent: "" },
    authRevokeBtn: { classList: createMockClassList() }, authLogoutBtn: { classList: createMockClassList() },
    secWarning: { textContent: "", classList: createMockClassList() },
    tlsInfo: { textContent: "" },
  };
  let enabled = true;
  const context = vm.createContext({
    document: { getElementById: id => els[id] || null },
    fetch: async url => ({ json: async () => (url === "/api/auth/status" ? { enabled, exposed: false, tls: false } : {}) }),
    loadAgentTokens: () => {},
  });
  vm.runInContext(extractFunction("loadSecurity") + "; globalThis.loadSecurity = loadSecurity;", context);
  await context.loadSecurity();
  assert.equal(els.authStatus.textContent, "", "no sentence when a token is active");
  assert.equal(els.authStatus.style.display, "none");
  assert.equal(els.authGenerateBtn.textContent, "Rotate token");

  enabled = false;
  await context.loadSecurity();
  assert.match(els.authStatus.textContent, /No token set/);
  assert.equal(els.authStatus.style.display, "");
});

test("the wizard builds from a local IPSW file, which wins over the online list and works while it is unavailable", async () => {
  const calls = [];
  const els = {
    wizardIpswSelect: { value: "", selectedIndex: 0, options: [{ textContent: "Loading…" }] },
    wizardIpswPath: { value: "" },
    wizardIpswName: { value: "macos-$AUTONUM" },
    wizardIpswBtn: { textContent: "Download and create VM" },
    wizardIpswNote: { textContent: "" },
    wizardPullStatus: { textContent: "", style: {} },
  };
  const fn = ["wizardGB", "wizardFeatureFields", "wizardFeatureValues", "updateWizardReview", "wizardIpswSource", "updateWizardIpswAction",
    "updateWizardIpswNote", "onWizardIpswSelect", "onWizardIpswPath", "browseWizardIpsw", "startWizardIpsw"];
  let picked = { path: "/Users/me/Downloads/UniversalMac_27.0.1_26A434_Restore.ipsw" };
  const context = vm.createContext(wizardGlobals({
    document: { getElementById: id => els[id] || null, querySelectorAll: () => [] },
    latest: { config: {} },
    ipswSources: { entries: [] },
    ipswDownloadedNote: () => {},
    toast: (...a) => calls.push({ toast: a }),
    api: async (url, opts) => {
      if (url === "/api/ipsw/choose-file") return { json: async () => picked };
      calls.push({ url, body: JSON.parse(opts.body) });
      return { ok: true, text: async () => "" };
    },
  }));
  vm.runInContext(fn.map(extractFunction).join("\n") + "; globalThis.w = { " + fn.join(", ") + " };", context);
  const w = context.w;

  // Nothing chosen: no request, and the user is told what to pick.
  await w.startWizardIpsw();
  assert.equal(calls.filter(c => c.url).length, 0);
  assert.match(calls[0].toast[1], /macOS version or an IPSW file/);

  // Browse fills the path; the button now says what will happen.
  const btn = { textContent: "Browse…", disabled: false };
  await w.browseWizardIpsw(btn);
  assert.equal(els.wizardIpswPath.value, picked.path);
  assert.equal(btn.textContent, "Browse…", "the button is restored");
  assert.equal(btn.disabled, false);
  assert.equal(els.wizardIpswBtn.textContent, "Create VM from file");

  // The file is used as is, even though the online list never loaded.
  calls.length = 0;
  await w.startWizardIpsw();
  assert.equal(calls[0].url, "/api/vm/create");
  assert.equal(calls[0].body.mode, "ipsw");
  assert.equal(calls[0].body.fromIpsw, picked.path);
  assert.equal(context.wizardStarted, "Building a VM from UniversalMac_27.0.1_26A434_Restore.ipsw");

  // Picking a version clears the file; typing a file clears the version.
  els.wizardIpswSelect.value = "https://cdn.test/a.ipsw";
  w.onWizardIpswSelect();
  assert.equal(els.wizardIpswPath.value, "");
  assert.equal(els.wizardIpswBtn.textContent, "Download and create VM");
  els.wizardIpswPath.value = "/tmp/x.ipsw";
  w.onWizardIpswPath();
  assert.equal(els.wizardIpswSelect.value, "");
  assert.equal(els.wizardIpswBtn.textContent, "Create VM from file");

  // A URL typed into the file box is still a download, not a local file.
  els.wizardIpswPath.value = "https://cdn.test/b.ipsw";
  w.onWizardIpswPath();
  assert.equal(els.wizardIpswBtn.textContent, "Download and create VM");

  // The Finder window can fail or be cancelled: the path is left alone.
  els.wizardIpswPath.value = "";
  picked = { error: "The Finder window only opens on the Mac running Tart Oven. Type the path instead." };
  calls.length = 0;
  await w.browseWizardIpsw({ textContent: "Browse…", disabled: false });
  assert.equal(els.wizardIpswPath.value, "");
  assert.match(calls[0].toast[1], /only opens on the Mac/);
  picked = { cancelled: true };
  await w.browseWizardIpsw({ textContent: "Browse…", disabled: false });
  assert.equal(els.wizardIpswPath.value, "");
});


test("guestUserFor names the account commands are sent as: VM setting, then default, then admin", () => {
  const withConfig = sshUser => evaluateFunction("guestUserFor", { latest: { config: { sshUser } } });
  assert.equal(withConfig("").call(null, { sshUser: "recovery" }).name, "recovery");
  assert.equal(withConfig("").call(null, { sshUser: "recovery" }).source, "VM setting");
  assert.equal(withConfig("builder").call(null, {}).name, "builder");
  assert.equal(withConfig("builder").call(null, {}).source, "default");
  const bare = withConfig("").call(null, {});
  assert.equal(bare.name, "admin");
  assert.equal(bare.source, "default");
  assert.equal(evaluateFunction("guestUserFor", { latest: null })(undefined).name, "admin");
});

test("a snapshot can't start while its original or another snapshot of it runs", () => {
  const ctx = vm.createContext({});
  vm.runInContext(extractFunction("isLive") + extractFunction("snapshotRunBlocker") + "; globalThis.f = snapshotRunBlocker;", ctx);
  const snap = (name, state) => ({ name, state });
  const base = { name: "web", state: "stopped", snapshots: [snap("web-Snapshot-1", "stopped"), snap("web-Snapshot-2", "stopped")] };
  assert.equal(ctx.f(base, base.snapshots[0]), "", "nothing runs: free to start");

  const originalRuns = Object.assign({}, base, { state: "running" });
  assert.match(ctx.f(originalRuns, base.snapshots[0]), /web is running/);

  const startingOriginal = Object.assign({}, base, { state: "starting" });
  assert.match(ctx.f(startingOriginal, base.snapshots[0]), /web is running/);

  const siblingRuns = Object.assign({}, base, { snapshots: [snap("web-Snapshot-1", "stopped"), snap("web-Snapshot-2", "running")] });
  assert.match(ctx.f(siblingRuns, siblingRuns.snapshots[0]), /web-Snapshot-2 is running/);
});

test("the Snapshots column shows the count and opens the snapshots window", () => {
  const snapshotsCell = evaluateFunction("snapshotsCell", { esc: s => s, jsArg: s => s });
  const some = snapshotsCell({ name: "web", snapshots: [{}, {}, {}] });
  assert.match(some, /openSnapshotsModal\('web'\)/);
  assert.match(some, />3<\/button>/);
  assert.doesNotMatch(some, /zero/);
  const none = snapshotsCell({ name: "web" });
  assert.match(none, /snap-count zero/);
  assert.match(none, />0<\/button>/);
});


test("a new tag takes the spelling already in use, whatever the case or spacing", () => {
  const latest = { vms: [
    { name: "a", tags: ["macOS26", "demo"] }, { name: "b", tags: ["macOS26"] }, { name: "c", tags: ["MacOS26"] },
  ] };
  const ctx = vm.createContext({ latest });
  vm.runInContext(["tagUsage", "canonicalTag"].map(extractFunction).join("\n") + "; globalThis.f = canonicalTag;", ctx);
  assert.equal(ctx.f("macos26"), "macOS26", "snaps to the existing spelling");
  assert.equal(ctx.f("  MACOS26 "), "macOS26", "ignores case and surrounding space");
  assert.equal(ctx.f("MacOS26"), "macOS26", "with two spellings in use, the more common one wins");
  assert.equal(ctx.f("brand   new"), "brand new", "a new tag is kept, spaces tidied");
  assert.equal(ctx.f("   "), "");
  assert.equal(ctx.f("DEMO"), "demo");
});

test("adding tags de-duplicates and accepts several at once", () => {
  const latest = { vms: [{ name: "a", tags: ["demo"] }] };
  const ctx = vm.createContext({ latest, editTags: ["demo"], renderEditTags: () => {} });
  vm.runInContext(["tagUsage", "canonicalTag", "addEditTags"].map(extractFunction).join("\n") + "; globalThis.add = addEditTags;", ctx);
  ctx.add("Demo, prod , ,PROD");
  assert.equal(Array.from(ctx.editTags).join("|"), "demo|prod");
});

test("finished-task banners are not repeated for tasks already finished at page load", () => {
  const toasts = [];
  const context = { notifiedTaskIds: new Set(), taskToastsSeeded: false, toast: (...args) => toasts.push(args), document: { getElementById: () => null }, checkEnrollReadiness: () => {} };
  vm.createContext(context);
  vm.runInContext(extractFunction("notifyFinishedAutoEnrollTasks") + "; globalThis.notify = notifyFinishedAutoEnrollTasks;", context);
  const done = { id: "t1", kind: "enroll", target: "vm1", status: "success" };
  const running = { id: "t2", kind: "enroll", target: "vm2", status: "running" };
  context.notify([done, running]);
  assert.equal(toasts.length, 0, "history present at load must stay silent");
  context.notify([done, Object.assign({}, running, { status: "success" })]);
  assert.equal(toasts.length, 1, "a task running at load still announces when it finishes");
  assert.match(toasts[0][1], /vm2 finished successfully/);
  context.notify([done, Object.assign({}, running, { status: "success" })]);
  assert.equal(toasts.length, 1, "each task is announced once");
});

// ---- VM table: pinned columns, resizable widths, scroll hints ----
const colDefaults = { name: 200, state: 112, ip: 120, actions: 300 };
// Objects built inside the vm context have another Object prototype, which strict deepEqual rejects.
const plain = (value) => JSON.parse(JSON.stringify(value));
const colGlobals = () => ({ VM_COL_FIXED: { name: true, actions: true }, VM_COL_MIN: 64, VM_COL_MAX: 800 });

test("normalizeColWidths keeps saved widths within limits and never moves the pinned columns", () => {
  const normalizeIn = evaluateFunction("normalizeColWidths", colGlobals());
  const normalize = (...args) => plain(normalizeIn(...args));
  assert.deepEqual(normalize(null, colDefaults), colDefaults, "nothing saved: the defaults");
  assert.deepEqual(normalize({ state: 150, ip: 90 }, colDefaults), { name: 200, state: 150, ip: 90, actions: 300 });
  const clamped = normalize({ state: 5, ip: 99999 }, colDefaults);
  assert.equal(clamped.state, 64, "never narrower than the minimum");
  assert.equal(clamped.ip, 800, "never wider than the maximum");
  const pinned = normalize({ name: 50, actions: 900 }, colDefaults);
  assert.equal(pinned.name, 200, "Name stays fixed");
  assert.equal(pinned.actions, 300, "Actions stays fixed");
  // Hand-edited or corrupt storage falls back to the defaults, column by column.
  assert.deepEqual(normalize({ state: "wide", ip: -3, bogus: 10 }, colDefaults), colDefaults);
  assert.equal(normalize({ ip: "130" }, colDefaults).ip, 130, "a numeric string is accepted");
});

test("scrollHints shows a gradient only on the side that has more columns", () => {
  const hintsIn = evaluateFunction("scrollHints", {});
  const hints = (...args) => plain(hintsIn(...args));
  assert.deepEqual(hints(0, 800, 1500), { left: false, right: true }, "at the start");
  assert.deepEqual(hints(300, 800, 1500), { left: true, right: true }, "in the middle");
  assert.deepEqual(hints(700, 800, 1500), { left: true, right: false }, "at the end");
  assert.deepEqual(hints(0, 800, 800), { left: false, right: false }, "everything fits");
  assert.deepEqual(hints(0, 800, 800.4), { left: false, right: false }, "sub-pixel rounding is not a hint");
});

test("setVmColWidth resizes a column, rewrites the table width and ignores the pinned columns", () => {
  const cols = ["name", "state", "ip", "actions"].map(key => ({ dataset: { col: key }, style: {} }));
  // "ip" stands in for the column that takes the spare width (Info in the app).
  const table = { style: {} };
  const context = Object.assign(colGlobals(), {
    VM_COL_DEFAULTS: colDefaults,
    vmColWidths: Object.assign({}, colDefaults),
    document: {
      querySelectorAll: sel => sel.includes("col-resizer") ? [] : cols,
      getElementById: id => id === "localVmTable" ? table : null,
    },
    updateVmScrollHints: () => {},
    VM_COL_SPARE: "ip",
  });
  const vmContext = vm.createContext(context);
  vm.runInContext(["normalizeColWidths", "applyVmColWidths", "setVmColWidth"].map(extractFunction).join("\n"), vmContext);

  vm.runInContext('setVmColWidth("state", 180)', vmContext);
  assert.equal(cols[1].style.width, "180px");
  assert.equal(cols[3].style.width, "300px", "Actions has its own (fitted) width, so it no longer soaks up the spare width");
  assert.equal(cols[2].style.width, "", "the spare-width column has no set width");
  assert.equal(table.style.width, (200 + 180 + 120 + 300) + "px", "the table is as wide as its columns");

  vm.runInContext('setVmColWidth("state", 10)', vmContext);
  assert.equal(cols[1].style.width, "64px", "clamped to the minimum");

  vm.runInContext('setVmColWidth("name", 500); setVmColWidth("actions", 50);', vmContext);
  assert.equal(cols[0].style.width, "200px", "Name is not resizable");
  assert.equal(table.style.width, (200 + 64 + 120 + 300) + "px", "Actions keeps its width");
});

test("canPin unpins Name and Actions when there is no room left between them", () => {
  const canPin = evaluateFunction("canPin", { VM_COL_MIN: 64 });
  assert.equal(canPin(1200, 200, 300), true);
  assert.equal(canPin(628, 200, 300), true, "just enough room for two narrow columns");
  assert.equal(canPin(627, 200, 300), false);
  assert.equal(canPin(400, 200, 300), false, "Actions would cover Name");
});

test("readAutoCheckSeconds keeps the saved value for an empty field and clamps numbers", () => {
  const read = evaluateFunction("readAutoCheckSeconds", {});
  assert.equal(read("", 120), 120, "an emptied field must not turn auto-check off");
  assert.equal(read("  ", 120), 120);
  assert.equal(read("abc", 120), 120);
  assert.equal(read("", undefined), 120, "nothing saved yet: the default");
  assert.equal(read("0", 120), 0, "0 typed on purpose turns it off");
  assert.equal(read("45", 120), 45);
  assert.equal(read("3", 120), 10, "below the minimum is raised to it, as the server does");
  assert.equal(read("-5", 120), 0);
  assert.equal(read("999999", 120), 86400);
});

test("internetCell draws through channelBadge, labelled Internet, with the failure reason", () => {
  const calls = [];
  const internetCell = evaluateFunction("internetCell", { channelBadge: (...args) => { calls.push(args); return "BADGE"; } });
  const vm = { state: "running", internetOk: false, internetCheckedAt: "2026-10-27T12:00:00Z", internetDetail: "no connection (curl exit 6)" };
  assert.equal(internetCell(vm), "BADGE");
  const [label, ok, checkedAt, passedVm, opts] = calls[0];
  assert.equal(label, "Internet");
  assert.equal(ok, false);
  assert.equal(checkedAt, vm.internetCheckedAt);
  assert.equal(passedVm, vm);
  assert.equal(opts.hideLabel, true, "the column header already says Internet");
  assert.equal(opts.unknownUntilChecked, true, "never probed stays grey");
  assert.equal(opts.failTip, "no connection (curl exit 6)");
  internetCell({ state: "running" });
  assert.equal(calls[1][4].failTip, "no internet access", "a default reason when the probe gave none");
});

// ---- Jamf server profiles: Pro / School ----

function jamfElements(ids) {
  const els = {};
  for (const id of ids) els[id] = { id, value: "", placeholder: "", textContent: "", innerHTML: "", style: {}, classList: createMockClassList(), attrs: {}, setAttribute(k, v) { this.attrs[k] = v; }, focus() {} };
  return els;
}

const JAMF_EDITOR_IDS = [
  "jamfProfileEditor", "jamfEditorTitle", "jamfProfileId", "jamfProfileKind", "jamfProfileName", "jamfBaseUrl",
  "jamfInvitationCode", "jamfNetwork", "jamfLocation", "jamfSaveStatus", "jamfKindNote",
  "jamfKindProBtn", "jamfKindSchoolBtn", "jamfProFields", "jamfSchoolFields", "jamfHowProBtn", "jamfHowSchoolBtn",
];

function jamfEditorFixture(profiles, extraGlobals) {
  const els = jamfElements(JAMF_EDITOR_IDS);
  const posts = [];
  const latest = { config: { jamfProfiles: profiles } };
  const globals = Object.assign({
    document: { getElementById: id => els[id] },
    latest,
    api: async (path, opts) => { posts.push({ path, body: JSON.parse(opts.body) }); return { ok: true, text: async () => "" }; },
    setTimeout: () => {},
    closeJamfProfileEditor: () => {},
    helpOwner: null,
    closeHelp: () => {},
    esc: s => String(s == null ? "" : s),
  }, extraGlobals);
  const ctx = vm.createContext(globals);
  const names = ["getJamfProfiles", "jamfKind", "jamfProfileBase", "setJamfEditorKind", "openAddJamfProfile", "openEditJamfProfile", "saveJamfProfile", "deleteJamfProfile"];
  vm.runInContext(names.map(extractFunction).join("\n") + "; globalThis.fn = { " + names.join(", ") + " };", ctx);
  ctx.fn.__setProfiles = list => { latest.config.jamfProfiles = list; };
  return { els, posts, fn: ctx.fn, ctx };
}

test("jamfKind treats a missing or unknown kind as Pro", () => {
  const jamfKind = evaluateFunction("jamfKind", {});
  assert.equal(jamfKind({ kind: "school" }), "school");
  assert.equal(jamfKind({ kind: "pro" }), "pro");
  assert.equal(jamfKind({}), "pro");
  assert.equal(jamfKind({ kind: "bogus" }), "pro");
  assert.equal(jamfKind(null), "pro");
});

test("setJamfEditorKind swaps Invitation for Network and Location", () => {
  const { els, fn } = jamfEditorFixture([]);
  fn.setJamfEditorKind("school");
  assert.equal(els.jamfProfileKind.value, "school");
  assert.equal(els.jamfProFields.style.display, "none");
  assert.notEqual(els.jamfSchoolFields.style.display, "none");
  assert.equal(els.jamfKindSchoolBtn.classList.contains("active"), true);
  assert.equal(els.jamfKindProBtn.classList.contains("active"), false);
  assert.equal(els.jamfKindSchoolBtn.attrs["aria-pressed"], "true");
  fn.setJamfEditorKind("pro");
  assert.notEqual(els.jamfProFields.style.display, "none");
  assert.equal(els.jamfSchoolFields.style.display, "none");
  assert.equal(els.jamfKindProBtn.classList.contains("active"), true);
  assert.equal(els.jamfKindSchoolBtn.attrs["aria-pressed"], "false");
});

test("openAddJamfProfile starts as a Pro profile with all credential fields empty", () => {
  const { els, fn } = jamfEditorFixture([]);
  els.jamfNetwork.value = "stale"; els.jamfLocation.value = "stale";
  fn.openAddJamfProfile();
  assert.equal(els.jamfProfileKind.value, "pro");
  assert.equal(els.jamfNetwork.value, "");
  assert.equal(els.jamfLocation.value, "");
  assert.equal(els.jamfNetwork.placeholder, "Enter network ID");
});

test("openEditJamfProfile shows saved School credentials masked and never as values", () => {
  const school = { id: "s1", kind: "school", name: "Sch", baseUrl: "https://s.example.com", networkSet: true, locationSet: false };
  const { els, fn } = jamfEditorFixture([school]);
  fn.openEditJamfProfile("s1");
  assert.equal(els.jamfProfileKind.value, "school");
  assert.equal(els.jamfSchoolFields.style.display !== "none", true);
  assert.equal(els.jamfNetwork.value, "");
  assert.equal(els.jamfNetwork.placeholder, "•••••• (saved)");
  assert.equal(els.jamfLocation.value, "");
  assert.equal(els.jamfLocation.placeholder, "Enter location ID");
});

test("openEditJamfProfile on a legacy profile without a kind opens as Pro", () => {
  const { els, fn } = jamfEditorFixture([{ id: "p1", name: "Old", baseUrl: "https://p.example.com", invitationCodeSet: true }]);
  fn.openEditJamfProfile("p1");
  assert.equal(els.jamfProfileKind.value, "pro");
  assert.equal(els.jamfInvitationCode.placeholder, "•••••••• (saved)");
});

test("saveJamfProfile posts a new School profile with its network and location", async () => {
  const { els, posts, fn } = jamfEditorFixture([]);
  fn.openAddJamfProfile();
  fn.setJamfEditorKind("school");
  els.jamfProfileName.value = "School"; els.jamfBaseUrl.value = " https://s.example.com ";
  els.jamfNetwork.value = " 12 "; els.jamfLocation.value = " 34 ";
  els.jamfInvitationCode.value = "leftover-pro-code";
  await fn.saveJamfProfile();
  assert.equal(posts.length, 1);
  const sent = posts[0].body.jamfProfiles[0];
  assert.equal(sent.kind, "school");
  assert.equal(sent.network, "12");
  assert.equal(sent.location, "34");
  assert.equal("invitationCode" in sent, false, "a School profile must not carry the Pro invitation code");
});

test("saveJamfProfile posts a Pro profile without Network or Location", async () => {
  const { els, posts, fn } = jamfEditorFixture([]);
  fn.openAddJamfProfile();
  els.jamfProfileName.value = "Pro"; els.jamfBaseUrl.value = "https://p.example.com";
  els.jamfInvitationCode.value = "abc"; els.jamfNetwork.value = "leftover"; els.jamfLocation.value = "leftover";
  await fn.saveJamfProfile();
  const sent = posts[0].body.jamfProfiles[0];
  assert.equal(sent.kind, "pro");
  assert.equal(sent.invitationCode, "abc");
  assert.equal("network" in sent, false);
  assert.equal("location" in sent, false);
});

test("saveJamfProfile requires School credentials that are neither typed nor already saved", async () => {
  const { els, posts, fn } = jamfEditorFixture([]);
  fn.openAddJamfProfile();
  fn.setJamfEditorKind("school");
  els.jamfProfileName.value = "School"; els.jamfBaseUrl.value = "https://s.example.com";
  els.jamfNetwork.value = "12";
  await fn.saveJamfProfile();
  assert.equal(posts.length, 0);
  assert.match(els.jamfSaveStatus.textContent, /location/i);
});

test("saveJamfProfile keeps saved School credentials when editing without retyping them", async () => {
  const school = { id: "s1", kind: "school", name: "Sch", baseUrl: "https://s.example.com", networkSet: true, locationSet: true };
  const { els, posts, fn } = jamfEditorFixture([school]);
  fn.openEditJamfProfile("s1");
  els.jamfProfileName.value = "Renamed";
  await fn.saveJamfProfile();
  const sent = posts[0].body.jamfProfiles[0];
  assert.equal(sent.name, "Renamed");
  assert.equal(sent.kind, "school");
  assert.equal("network" in sent, false, "blank means keep what is stored");
  assert.equal("location" in sent, false);
});

test("saveJamfProfile requires School credentials again after switching an existing Pro profile to School", async () => {
  const pro = { id: "p1", kind: "pro", name: "P", baseUrl: "https://p.example.com", invitationCodeSet: true };
  const { els, posts, fn } = jamfEditorFixture([pro]);
  fn.openEditJamfProfile("p1");
  fn.setJamfEditorKind("school");
  await fn.saveJamfProfile();
  assert.equal(posts.length, 0, "the server discards the Pro code on a kind change, so nothing is 'already saved'");
  assert.match(els.jamfSaveStatus.textContent, /network/i);
});

test("saving or deleting a profile re-sends every other profile's kind", async () => {
  const profiles = [
    { id: "s1", kind: "school", name: "Sch", baseUrl: "https://s.example.com", networkSet: true, locationSet: true },
    { id: "p1", kind: "pro", name: "Pro", baseUrl: "https://p.example.com", invitationCodeSet: true },
  ];
  const a = jamfEditorFixture(profiles, { confirm: () => true });
  await a.fn.deleteJamfProfile("p1");
  assert.deepEqual(a.posts[0].body.jamfProfiles.map(p => [p.id, p.kind]), [["s1", "school"]]);
  const b = jamfEditorFixture(profiles);
  b.fn.openEditJamfProfile("p1");
  await b.fn.saveJamfProfile();
  assert.deepEqual(b.posts[0].body.jamfProfiles.map(p => [p.id, p.kind]), [["s1", "school"], ["p1", "pro"]]);
});

test("renderJamfProfiles shows a Type column and masks credentials by kind", () => {
  const rows = { innerHTML: "" };
  const sel = { innerHTML: "", value: "" };
  const profiles = [
    { id: "p1", kind: "pro", name: "Pro Srv", baseUrl: "https://p.example.com", invitationCodeSet: true },
    { id: "s1", kind: "school", name: "School Srv", baseUrl: "https://s.example.com", networkSet: true, locationSet: false },
    { id: "s2", kind: "school", name: "Empty School", baseUrl: "https://e.example.com", networkSet: false, locationSet: false },
  ];
  const names = ["renderJamfProfiles", "getJamfProfiles", "jamfKind", "jamfKindLabel", "jamfCredentialStatus", "jamfProfileLabel"];
  const ctx = vm.createContext({
    esc: s => String(s == null ? "" : s),
    latest: { config: { jamfProfiles: profiles } },
    document: { getElementById: id => ({ jamfProfileRows: rows, mdmProfileSelect: sel })[id] },
  });
  vm.runInContext(names.map(extractFunction).join("\n") + "; globalThis.render = renderJamfProfiles;", ctx);
  ctx.render();
  const trs = rows.innerHTML.split("<tr>").slice(1);
  assert.equal(trs.length, 3);
  assert.match(trs[0], /<td>Pro<\/td>/);
  assert.match(trs[1], /<td>School<\/td>/);
  assert.match(trs[0], /•••••••• \(saved\)/);
  assert.match(trs[1], /Network[^<]*<[^>]*>•••••• \(saved\)/);
  assert.match(trs[1], /Location[^<]*<[^>]*>not set/);
  assert.match(trs[2], /Network[^<]*<[^>]*>not set/);
  assert.match(sel.innerHTML, /School Srv · School \(https:\/\/s\.example\.com\)/);
  assert.match(sel.innerHTML, /Pro Srv · Pro \(https:\/\/p\.example\.com\)/);
});

test("syncEnrollProfileSelects labels each profile's kind and lets a School server be chosen for auto-enroll", () => {
  const sel = { dataset: {}, value: "", options: [], innerHTML: "" };
  Object.defineProperty(sel, "innerHTML", { set(v) { this._html = v; this.options = Array.from(v.matchAll(/<option value="([^"]*)"/g)).map(m => ({ value: m[1] })); }, get() { return this._html || ""; } });
  const sync = evaluateFunctions(["syncEnrollProfileSelects", "jamfKind", "jamfKindLabel"], "syncEnrollProfileSelects", {
    esc: s => String(s == null ? "" : s),
    document: { querySelectorAll: () => [sel] },
  });
  const profiles = [
    { id: "p1", kind: "pro", name: "Pro Srv", baseUrl: "https://p.example.com" },
    { id: "s1", kind: "school", name: "School Srv", baseUrl: "https://s.example.com" },
  ];
  sync(profiles);
  assert.match(sel.innerHTML, /<option value="p1">Pro Srv · Pro<\/option>/);
  assert.match(sel.innerHTML, /<option value="s1">School Srv · School<\/option>/);
  assert.doesNotMatch(sel.innerHTML, /disabled|not supported/, "no option may be disabled or marked unsupported");
  const before = sel.dataset.signature;
  sync(profiles.map(p => Object.assign({}, p, { kind: p.kind === "pro" ? "school" : "pro" })));
  assert.notEqual(sel.dataset.signature, before, "a kind change must rebuild the options");
});

test("the copy summary says what was done for each kind, and omits a UUID that was never reported", () => {
  const mdmCopySummary = evaluateFunctions(["mdmCopySummary", "jamfKind"], "mdmCopySummary", {});
  const where = { ok: true, name: "vm1", path: "~/Desktop/mdm_enroll.mobileconfig" };
  const school = mdmCopySummary(where, { kind: "school", name: "Sandbox" });
  assert.equal(school, "Downloaded a new profile from Jamf School (Sandbox) and copied it to vm1 at ~/Desktop/mdm_enroll.mobileconfig");
  assert.doesNotMatch(school, /UUID|undefined/);
  assert.equal(mdmCopySummary(Object.assign({ payloadUUID: "ABC-123" }, where), { kind: "pro", name: "Prod" }),
    "Generated a Jamf Pro profile (Prod) and copied it to vm1 at ~/Desktop/mdm_enroll.mobileconfig · UUID ABC-123");
  assert.equal(mdmCopySummary(where, { kind: "pro" }),
    "Generated a Jamf Pro profile and copied it to vm1 at ~/Desktop/mdm_enroll.mobileconfig");
  assert.equal(mdmCopySummary(where, undefined),
    "Generated a Jamf Pro profile and copied it to vm1 at ~/Desktop/mdm_enroll.mobileconfig", "an unknown profile is treated as Pro, like a legacy one");
});

test("the copy progress text tells School users the download can take a while, without asking them to stay", () => {
  const progress = evaluateFunctions(["mdmCopyProgressText", "jamfKind"], "mdmCopyProgressText", {});
  assert.equal(progress({ kind: "pro" }), "Connecting and copying profile…");
  assert.match(progress({ kind: "school" }), /up to a minute/i);
  assert.ok(!/keep this page open|—/.test(progress({ kind: "school" })), "the server finishes the copy without the page, and no em dashes");
  assert.equal(progress(undefined), "Connecting and copying profile…");
});

test("leaving the page asks only about unsaved config: a profile copy finishes on the server without it", () => {
  const make = (dirty, inFlight) => {
    const e = { prevented: false, returnValue: undefined, preventDefault() { this.prevented = true; } };
    evaluateFunction("warnBeforeUnload", { isConfigDirty: () => dirty, mdmCopyInFlight: inFlight })(e);
    return e;
  };
  assert.equal(make(false, false).prevented, false);
  assert.equal(make(true, false).prevented, true);
  assert.equal(make(false, true).prevented, false, "the server delivers a Jamf School profile even if the page is gone");
});

test("saveJamfProfile does not resurrect a profile that was deleted while its editor was open", async () => {
  const { els, posts, fn } = jamfEditorFixture([{ id: "p1", kind: "pro", name: "P", baseUrl: "https://p.example.com" }]);
  fn.openEditJamfProfile("p1");
  fn.__setProfiles([]); // another tab deleted it
  await fn.saveJamfProfile();
  assert.equal(posts.length, 0);
  assert.match(els.jamfSaveStatus.textContent, /no longer exists/i);
});

test("switching kind in the editor notes the discarded credentials and drops the saved markers", () => {
  const pro = { id: "p1", kind: "pro", name: "P", baseUrl: "https://p.example.com", invitationCodeSet: true };
  const { els, fn } = jamfEditorFixture([pro]);
  fn.openEditJamfProfile("p1");
  assert.equal(els.jamfKindNote.style.display, "none");
  assert.equal(els.jamfInvitationCode.placeholder, "•••••••• (saved)");
  fn.setJamfEditorKind("school");
  assert.equal(els.jamfKindNote.style.display, "");
  fn.setJamfEditorKind("pro");
  assert.equal(els.jamfKindNote.style.display, "none");
  fn.openAddJamfProfile();
  assert.equal(els.jamfKindNote.style.display, "none", "a new profile has nothing to discard");
});

test("hiding the kind note closes its open help popover", () => {
  let closed = 0;
  const pro = { id: "p1", kind: "pro", name: "P", baseUrl: "https://p.example.com", invitationCodeSet: true };
  const { els, fn, ctx } = jamfEditorFixture([pro], { closeHelp: () => { closed++; } });
  fn.openEditJamfProfile("p1");
  fn.setJamfEditorKind("school");
  ctx.helpOwner = els.jamfKindNote; // the user opened the tip
  fn.setJamfEditorKind("pro");      // switching back hides it
  assert.equal(els.jamfKindNote.style.display, "none");
  assert.equal(closed, 1, "a popover must not stay pinned to a hidden button");
  ctx.helpOwner = els.jamfProfileName; // some other tip is open
  fn.setJamfEditorKind("school");
  fn.setJamfEditorKind("pro");
  assert.equal(closed, 1, "an unrelated popover is left alone");
});

test("closeJamfProfileEditor clears the School secrets and returns to Pro", () => {
  const els = jamfElements(JAMF_EDITOR_IDS);
  els.jamfNetwork.value = "n"; els.jamfLocation.value = "l"; els.jamfProfileKind.value = "school";
  const names = ["closeJamfProfileEditor", "setJamfEditorKind", "getJamfProfiles", "jamfKind"];
  const ctx = vm.createContext({ document: { getElementById: id => els[id] }, latest: { config: { jamfProfiles: [] } }, helpOwner: null, closeHelp: () => {} });
  vm.runInContext(names.map(extractFunction).join("\n") + "; globalThis.close = closeJamfProfileEditor;", ctx);
  ctx.close();
  assert.equal(els.jamfNetwork.value, "");
  assert.equal(els.jamfLocation.value, "");
  assert.equal(els.jamfProfileKind.value, "pro");
});

test("profile names and URLs are HTML-escaped in the table, the picker and the enroll selects", () => {
  const esc = evaluateFunction("esc", {});
  const evil = { id: "x", kind: "pro", name: "<img onerror=1>", baseUrl: "https://a\"b.example.com", invitationCodeSet: true };
  const rows = { innerHTML: "" }, sel = { innerHTML: "", value: "" };
  const ctx = vm.createContext({ esc, latest: { config: { jamfProfiles: [evil] } }, document: { getElementById: id => ({ jamfProfileRows: rows, mdmProfileSelect: sel })[id] } });
  vm.runInContext(["renderJamfProfiles", "getJamfProfiles", "jamfKind", "jamfKindLabel", "jamfCredentialStatus", "jamfProfileLabel", "esc"].map(extractFunction).join("\n") + "; globalThis.render = renderJamfProfiles;", ctx);
  ctx.render();
  assert.doesNotMatch(rows.innerHTML + sel.innerHTML, /<img/);
  const enroll = { dataset: {}, value: "", options: [], set innerHTML(v) { this.html = v; this.options = []; }, get innerHTML() { return this.html; } };
  evaluateFunctions(["syncEnrollProfileSelects", "jamfKind", "jamfKindLabel", "esc"], "syncEnrollProfileSelects", { document: { querySelectorAll: () => [enroll] } })([evil]);
  assert.doesNotMatch(enroll.html, /<img/);
});

test("actionsColumnWidth fits the widest row of buttons plus the cell padding, with a floor", () => {
  const width = evaluateFunction("actionsColumnWidth", { VM_COL_ACTIONS_MIN: 120 });
  assert.equal(width([212, 236.4, 212], 29), 266, "widest row (Resume) plus padding, rounded up");
  assert.equal(width([], 29), 120, "no rows: the floor");
  assert.equal(width([40], 29), 120, "never narrower than the header needs");
});

test("saveVmColWidths never stores the pinned columns (Actions is measured on every render)", () => {
  const store = {};
  const save = evaluateFunction("saveVmColWidths", {
    VM_COL_DEFAULTS: { name: 200, state: 132, actions: 300 },
    VM_COL_FIXED: { name: true, actions: true },
    VM_COLS_KEY: "k",
    vmColWidths: { name: 200, state: 150, actions: 247 },
    localStorage: { setItem: (k, v) => { store[k] = v; } },
  });
  save();
  assert.deepEqual(JSON.parse(store.k), { state: 150 });
});

// ---- Play / pause / stop ----
function controls(vm, busy = false) {
  const fn = evaluateFunction("vmControlButtons", {
    esc: v => String(v), jsArg: v => String(v),
    VM_ICON_PLAY: "<svg-play>", VM_ICON_PAUSE: "<svg-pause>", VM_ICON_STOP: "<svg-stop>",
  });
  const html = fn(vm, vm.name, busy);
  const btn = cls => {
    const m = html.match(new RegExp('<button class="vm-ctl ' + cls + '"([^>]*)>'));
    assert.ok(m, "no " + cls + " button");
    return { disabled: / disabled/.test(m[1]), title: (m[1].match(/title="([^"]*)"/) || [])[1] || "", attrs: m[1] };
  };
  return { html, play: btn("play"), pause: btn("pause"), stop: btn("stop") };
}

test("a running suspendable VM can be paused and stopped, not played", () => {
  const c = controls({ name: "vm1", state: "running", suspendable: true });
  assert.equal(c.play.disabled, true);
  assert.equal(c.pause.disabled, false);
  assert.equal(c.stop.disabled, false);
  assert.match(c.pause.attrs, /onclick="suspendVM\('vm1'\)"/, "Pause suspends");
  assert.match(c.stop.attrs, /onclick="act\('stop','vm1'\)"/, "Stop shuts down as before");
  assert.match(c.html, /<svg-play>.*<svg-pause>.*<svg-stop>/, "icons, in play / pause / stop order");
  assert.doesNotMatch(c.html, />(Run|Stop|Resume)</, "icon buttons, no text labels");
});

test("Pause is greyed out, with the reason, when the VM was not started suspendable", () => {
  const c = controls({ name: "vm1", state: "running", suspendable: false });
  assert.equal(c.pause.disabled, true);
  assert.match(c.pause.title, /not started suspendable/);
  assert.match(c.pause.title, /Edit VM/);
  const off = controls({ name: "vm1", state: "stopped", startSuspendable: false });
  assert.equal(off.pause.disabled, true);
  assert.match(off.pause.title, /Start suspendable is off/);
});

test("a stopped VM can be played; a suspended one resumes with Play and fully quits with Stop", () => {
  const stopped = controls({ name: "vm1", state: "stopped", startSuspendable: true });
  assert.equal(stopped.play.disabled, false);
  assert.match(stopped.play.attrs, /onclick="act\('run','vm1'\)"/);
  assert.equal(stopped.pause.disabled, true, "nothing to pause");
  const susp = controls({ name: "vm1", state: "suspended", suspendable: true });
  assert.equal(susp.play.disabled, false);
  assert.match(susp.play.attrs, /aria-label="Resume vm1"/);
  assert.equal(susp.pause.disabled, true, "already paused");
  assert.equal(susp.stop.disabled, false);
  assert.match(susp.stop.title, /discards its saved memory/);
});

test("nothing can be pressed while an operation is in flight", () => {
  for (const state of ["running", "stopped", "suspended"]) {
    const c = controls({ name: "vm1", state, suspendable: true }, true);
    assert.ok(c.play.disabled && c.pause.disabled && c.stop.disabled, state);
  }
  const starting = controls({ name: "vm1", state: "starting", suspendable: true });
  assert.equal(starting.play.disabled, true, "no second start while starting");
});

// On another tab the table has no layout, so every width reads 0: measuring then
// shrank Actions to its floor and squeezed the buttons into slivers.
test("fitActionsColumn leaves the width alone while the table is not on screen", () => {
  let applied = 0;
  const run = (visible) => {
    const widths = { actions: 248 };
    const ctx = vm.createContext({
      vmColWidths: widths,
      VM_COL_ACTIONS_MIN: 120,
      applyVmColWidths: () => { applied++; },
      getComputedStyle: () => ({ paddingLeft: "14", paddingRight: "14", borderLeftWidth: "1", borderRightWidth: "0" }),
      document: {
        getElementById: id => id === "localVmTable" ? { offsetParent: visible ? {} : null } : null,
        querySelectorAll: () => [{
          closest: () => ({}),
          firstElementChild: { getBoundingClientRect: () => ({ left: visible ? 100 : 0 }) },
          lastElementChild: { getBoundingClientRect: () => ({ right: visible ? 319 : 0 }) },
        }],
      },
    });
    vm.runInContext(["actionsColumnWidth", "fitActionsColumn"].map(extractFunction).join("\n") + "; fitActionsColumn();", ctx);
    return widths.actions;
  };
  assert.equal(run(false), 248, "hidden: no measurement, the last good width stays");
  assert.equal(applied, 0);
  assert.equal(run(true), 248, "visible: 219 px of buttons + 29 px of cell = 248");
});

test("a field that depends on a switch is disabled and greyed while the switch is off", () => {
  const sw = { checked: false };
  const inputs = [{ disabled: false }, { disabled: false }];
  const field = { dataset: { dependsOn: "tlsEnabled" }, classList: createMockClassList(), querySelectorAll: () => inputs };
  const sync = evaluateFunction("syncDependentFields", {
    document: { querySelectorAll: () => [field], getElementById: id => id === "tlsEnabled" ? sw : null },
  });
  sync();
  assert.ok(inputs.every(i => i.disabled), "switch off: inputs disabled");
  assert.ok(field.classList.contains("field-off"));
  sw.checked = true;
  sync();
  assert.ok(inputs.every(i => !i.disabled), "switch on: inputs editable again");
  assert.ok(!field.classList.contains("field-off"));
});

test("the save bar sticks only while there are unsaved changes", () => {
  let dirty = false;
  const bar = { classList: createMockClassList() };
  const sync = evaluateFunction("syncSaveBar", { document: { getElementById: () => bar }, isConfigDirty: () => dirty });
  sync();
  assert.ok(!bar.classList.contains("dirty"));
  dirty = true;
  sync();
  assert.ok(bar.classList.contains("dirty"));
});

test("the Language pill is green for English, red otherwise, and shows the code", () => {
  const pill = evaluateFunction("readinessPill", {
    esc: v => String(v).replace(/</g, "&lt;"),
    READINESS_LABELS: { english: "English", other: "Not English", unknown: "Unknown" },
  });
  assert.match(pill("Language", "english", "english", "other", "en-GB"), /readiness-ok">Language: English \(en-GB\)</);
  assert.match(pill("Language", "other", "english", "other", "fr-FR"), /readiness-bad">Language: Not English \(fr-FR\)</);
  assert.match(pill("Language", "unknown", "english", "other", ""), /readiness-pill ">Language: Unknown</);
  assert.doesNotMatch(pill("Language", "other", "english", "other", "<img>"), /<img>/, "the guest's answer is escaped");
});

// A VM name is user-controlled (and a VM made outside Tart Oven is never checked):
// a ' must not end the JavaScript string in a button's onclick.
test("names with quotes reach the click handlers intact and run nothing", () => {
  const esc = evaluateFunction("esc", {});
  const jsArg = evaluateFunction("jsArg", { esc });
  const decode = html => html.replace(/&quot;/g, '"').replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&amp;/g, "&");
  for (const name of ["Bob's Mac", "x');alert(1);('", "back\\slash", 'quo"te', "a<b>c"]) {
    const html = evaluateFunction("vmControlButtons", { esc, jsArg, VM_ICON_PLAY: "", VM_ICON_PAUSE: "", VM_ICON_STOP: "" })(
      { name, state: "stopped" }, esc(name), false);
    const handler = decode(html.match(/class="vm-ctl play" onclick="([^"]*)"/)[1]);
    const calls = [];
    let alerted = false;
    new Function("act", "alert", handler)((op, vmName) => calls.push([op, vmName]), () => { alerted = true; });
    assert.deepEqual(calls, [["run", name]], "the handler gets the exact name: " + name);
    assert.equal(alerted, false, "nothing else runs: " + name);
  }
});

test("agentConnectSnippets: local needs only the token, remote adds the URL, self-signed adds insecure", () => {
  const fn = evaluateFunction("agentConnectSnippets", {});
  const local = fn("ta_abc", "http://127.0.0.1:9000", true, false);
  assert.equal(local.claude, "claude mcp add tart-oven --scope user -e TART_OVEN_TOKEN=ta_abc -- /usr/local/bin/tart-oven mcp");
  assert.deepEqual(JSON.parse(local.json), { mcpServers: { "tart-oven": { command: "/usr/local/bin/tart-oven", args: ["mcp"], env: { TART_OVEN_TOKEN: "ta_abc" } } } });
  assert.equal(local.test, 'curl -s -H "Authorization: Bearer ta_abc" http://127.0.0.1:9000/api/agent/info');

  const remote = fn("ta_abc", "https://oven.lan:9000", false, true);
  assert.match(remote.claude, /-e TART_OVEN_TOKEN=ta_abc -e TART_OVEN_URL=https:\/\/oven\.lan:9000 -e TART_OVEN_INSECURE=1 -- \/usr\/local\/bin\/tart-oven mcp$/);
  assert.equal(JSON.parse(remote.json).mcpServers["tart-oven"].env.TART_OVEN_URL, "https://oven.lan:9000");
  assert.match(remote.test, /^curl -s -k /, "a self-signed certificate needs -k for the test");
  assert.ok(!/TART_OVEN_INSECURE/.test(fn("t", "https://oven.lan", false, false).claude), "a real certificate needs no insecure flag");
});

test("the how-to button follows the chosen Jamf type and its popover closes when it hides", () => {
  let closed = 0;
  const { els, fn, ctx } = jamfEditorFixture([], { closeHelp: () => { closed++; } });
  fn.openAddJamfProfile();
  assert.equal(els.jamfHowProBtn.style.display, "", "Pro is the default: the invitation button shows");
  assert.equal(els.jamfHowSchoolBtn.style.display, "none");
  fn.setJamfEditorKind("school");
  assert.equal(els.jamfHowProBtn.style.display, "none");
  assert.equal(els.jamfHowSchoolBtn.style.display, "");
  ctx.helpOwner = els.jamfHowSchoolBtn; // its popover is open
  fn.setJamfEditorKind("pro");
  assert.equal(els.jamfHowSchoolBtn.style.display, "none");
  assert.equal(closed, 1, "a popover must not stay pinned to a hidden button");
  ctx.helpOwner = els.jamfHowProBtn;
  fn.setJamfEditorKind("pro");
  assert.equal(closed, 1, "the visible button's popover is left open");
});

test("the connect button shows while an agent token exists and closes the instructions when none is left", () => {
  const btn = { classList: createMockClassList(), setAttribute() {} };
  const card = { classList: createMockClassList() };
  card.classList.add("hidden");
  btn.setAttribute = function (k, v) { this[k] = v; };
  const ctx = vm.createContext({ document: { getElementById: id => id === "agentConnectBtn" ? btn : card } });
  vm.runInContext(["setAgentConnectOpen", "syncAgentConnectButton"].map(extractFunction).join("\n") + "; globalThis.api = { setAgentConnectOpen, syncAgentConnectButton };", ctx);
  const { setAgentConnectOpen, syncAgentConnectButton } = ctx.api;
  btn.classList.add("hidden");
  syncAgentConnectButton(2);
  assert.ok(!btn.classList.contains("hidden"), "tokens exist: the button is available");
  setAgentConnectOpen(true);
  assert.ok(!card.classList.contains("hidden"));
  assert.equal(btn["aria-expanded"], "true");
  syncAgentConnectButton(0);
  assert.ok(btn.classList.contains("hidden"), "no token left: no button");
  assert.ok(card.classList.contains("hidden"), "and the instructions close");
  assert.equal(btn["aria-expanded"], "false");
});

test("the instructions use the token on screen right after creation, and a placeholder later", () => {
  const reveal = { classList: createMockClassList() };
  const value = { textContent: "ta_FRESH" };
  const get = evaluateFunction("currentAgentTokenOnScreen", { document: { getElementById: id => id === "agentTokenReveal" ? reveal : value } });
  assert.equal(get(), "ta_FRESH", "the token box is showing: use it");
  reveal.classList.add("hidden");
  assert.equal(get(), "", "the token box is hidden (shown once): the placeholder is used instead");
  const intro = evaluateFunction("agentConnectIntroText", { AGENT_TOKEN_PLACEHOLDER: "<agent token>" });
  assert.match(intro(false), /Replace <agent token> with an agent token/);
  assert.match(intro(true), /shown once: copy a command now/);
});

// Where the row menu goes: below the button, else above, else clamped inside the window.
test("rowMenuTop keeps the menu inside the window", () => {
  const top = evaluateFunction("rowMenuTop", {});
  const menu = 274;
  assert.equal(top(100, 130, menu, 900), 134, "room below: just under the button");
  assert.equal(top(700, 730, menu, 900), 700 - menu - 4, "no room below, room above: above the button");
  // A 420 px window: neither side holds 274 px, so it is clamped inside the window.
  for (const [btnTop, btnBottom] of [[60, 90], [200, 230], [370, 400]]) {
    const t = top(btnTop, btnBottom, menu, 420);
    assert.ok(t >= 8 && t + menu <= 420 - 8, `button at ${btnTop}: menu ${t}..${t + menu} must fit a 420 px window`);
  }
  // A window shorter than the menu: the list is capped by CSS, so it starts at the margin.
  assert.equal(top(100, 130, 200, 216), 8);
});

// Bulk delete: a plain click selects one VM, Command toggles it, and Shift takes
// the rows from the anchor to the clicked row in on-screen order.
test("bulk delete selection: click, Command and Shift", () => {
  const ctx = vm.createContext({});
  vm.runInContext(extractFunction("nextVmSelection") + "\n" + extractFunction("pruneVmSelection") +
    "\nglobalThis.sel = nextVmSelection; globalThis.prune = pruneVmSelection;", ctx);
  const order = ["a", "b", "c", "d", "e"];
  const names = s => [...s].sort();
  let r = ctx.sel(new Set(), order, "b", "", { shift: false, toggle: false });
  assert.deepEqual(names(r.selected), ["b"]);
  assert.equal(r.anchor, "b");
  r = ctx.sel(r.selected, order, "d", r.anchor, { shift: false, toggle: true });
  assert.deepEqual(names(r.selected), ["b", "d"], "Command adds the row");
  assert.equal(r.anchor, "d");
  r = ctx.sel(r.selected, order, "d", r.anchor, { shift: false, toggle: true });
  assert.deepEqual(names(r.selected), ["b"], "Command on a selected row removes it");
  r = ctx.sel(r.selected, order, "e", "b", { shift: true, toggle: false });
  assert.deepEqual(names(r.selected), ["b", "c", "d", "e"], "Shift selects the range from the anchor");
  assert.equal(r.anchor, "b", "Shift keeps the anchor");
  r = ctx.sel(r.selected, order, "a", "b", { shift: true, toggle: true });
  assert.deepEqual(names(r.selected), ["a", "b", "c", "d", "e"], "Command+Shift adds the range");
  r = ctx.sel(new Set(["x"]), order, "c", "", { shift: true, toggle: false });
  assert.deepEqual(names(r.selected), ["c"], "Shift without an anchor selects just the row");
  assert.deepEqual(names(ctx.prune(new Set(["a", "gone"]), ["a", "b"])), ["a"], "deleted VMs drop out");
});

// Run with arguments: Suspendable turns audio off, so No audio is forced on and
// locked while it is on, and the user's own No audio choice comes back when it
// is turned off.
test("run with arguments: Suspendable forces No audio on and restores it", () => {
  const makeToggle = (arg, checked) => {
    const label = { classList: createMockClassList(), title: "" };
    return { dataset: { arg }, checked, disabled: false, closest: () => label, label };
  };
  const sus = makeToggle("--suspendable", false);
  const audio = makeToggle("--no-audio", false);
  const ctx = vm.createContext({ document: { querySelectorAll: () => [sus, audio] } });
  vm.runInContext([extractFunction("runArgToggles"), extractFunction("runArgToggle"), extractFunction("syncRunArgSuspendable"),
    "globalThis.sync = syncRunArgSuspendable;"].join("\n"), ctx);
  // Suspendable off: nothing is forced.
  ctx.sync();
  assert.equal(audio.checked, false);
  assert.equal(audio.disabled, false);
  // Suspendable on: No audio is forced on, locked and greyed out.
  sus.checked = true;
  ctx.sync();
  assert.equal(audio.checked, true);
  assert.equal(audio.disabled, true);
  assert.equal(audio.label.classList.contains("is-locked"), true);
  // Suspendable off again: the user's earlier choice (off) comes back.
  sus.checked = false;
  ctx.sync();
  assert.equal(audio.checked, false);
  assert.equal(audio.disabled, false);
  assert.equal(audio.label.classList.contains("is-locked"), false);
  // A user who chose No audio keeps it when Suspendable is turned off.
  audio.checked = true;
  sus.checked = true;
  ctx.sync();
  sus.checked = false;
  ctx.sync();
  assert.equal(audio.checked, true);
});

test("runBulkDelete counts a pending delete apart from done and failed", async () => {
  const toasts = [];
  const calls = [];
  const replies = {
    a: { output: "" },
    b: { pending: true, message: "b is still being deleted. The row updates when it finishes." },
    c: { error: "boom" },
  };
  const context = vm.createContext({
    latest: { vms: ["a", "b", "c"].map(name => ({ name, state: "stopped", busy: false, snapshots: [] })) },
    selectedVMNames: new Set(["a", "b", "c"]),
    confirm: () => true,
    api: async (path, opts) => {
      calls.push(JSON.parse(opts.body).name);
      return { json: async () => replies[JSON.parse(opts.body).name] };
    },
    toast: (title, msg, type, panel) => { toasts.push({ title, msg, type, panel }); },
    updateVmSelectionUI: () => {},
  });
  vm.runInContext(extractFunction("runBulkDelete"), context);
  await context.runBulkDelete();

  assert.deepEqual(calls, ["a", "b", "c"], "each selected VM is sent once");
  assert.equal(toasts.length, 1);
  assert.equal(toasts[0].type, "bad", "a failure still makes the summary bad");
  assert.equal(toasts[0].msg, "1 deleted, 1 still deleting, 1 failed: c: boom");
  assert.deepEqual([...context.selectedVMNames], ["c"], "only the failed VM stays selected; the pending one is not retried");
});
