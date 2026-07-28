const HASH_MAX = 4294967296; // 2^32
const CENTER = 300;
const ARC_INNER = 190;
const ARC_OUTER = 230;
const DOT_RADIUS = 4;
const IMPACT_SAMPLE_SIZE = 300;
const HISTORY_MAX = 500;
const HISTORY_RADIUS = ARC_INNER - 15;

const svg = d3.select("#ring");
const arcLayer = svg.append("g").attr("class", "arc-layer");
const dotLayer = svg.append("g").attr("class", "dot-layer");
const historyLayer = svg.append("g").attr("class", "history-layer");
const markerLayer = svg.append("g").attr("class", "marker-layer");

const palette = d3.schemeTableau10.concat(d3.schemeSet3);
const colorOf = (() => {
  const assigned = new Map();
  return (nodeID) => {
    if (!assigned.has(nodeID)) {
      assigned.set(nodeID, palette[assigned.size % palette.length]);
    }
    return assigned.get(nodeID);
  };
})();

let prevVnodes = null; // vnodes from before the most recent change, for impact diffing
let keyHistory = []; // rolling window of the most recent looked-up keys, oldest first
let simRunning = false;
const sampleKeys = Array.from({ length: IMPACT_SAMPLE_SIZE }, (_, i) => `sample-key-${i}`);
const sampleHashes = sampleKeys.map(fnv1a32);

// Must match hashring.HashKey (fnv1a, 32-bit) exactly so client-side impact
// estimates agree with what the server would actually return from GetNode.
function fnv1a32(str) {
  const bytes = new TextEncoder().encode(str);
  let hash = 0x811c9dc5;
  for (const b of bytes) {
    hash ^= b;
    hash = Math.imul(hash, 0x01000193) >>> 0;
  }
  return hash >>> 0;
}

function angleOf(hash) {
  return (hash / HASH_MAX) * 2 * Math.PI;
}

// Mirrors HashRing.GetNode's sort.Search + wraparound logic.
function findOwner(vnodes, hash) {
  let lo = 0,
    hi = vnodes.length;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    if (vnodes[mid].hash >= hash) hi = mid;
    else lo = mid + 1;
  }
  return lo === vnodes.length ? vnodes[0].nodeID : vnodes[lo].nodeID;
}

function ownershipArcs(vnodes) {
  if (vnodes.length === 0) return [];
  const arcs = [];
  for (let i = 0; i < vnodes.length; i++) {
    const v = vnodes[i];
    let startAngle, endAngle;
    if (i === 0) {
      const lastHash = vnodes[vnodes.length - 1].hash;
      startAngle = angleOf(lastHash);
      endAngle = 2 * Math.PI + angleOf(v.hash);
    } else {
      startAngle = angleOf(vnodes[i - 1].hash);
      endAngle = angleOf(v.hash);
    }
    arcs.push({ nodeID: v.nodeID, hash: v.hash, startAngle, endAngle });
  }
  return arcs;
}

function renderRing(state) {
  const vnodes = state.vnodes;
  const arcGen = d3
    .arc()
    .innerRadius(ARC_INNER)
    .outerRadius(ARC_OUTER);

  const arcs = arcLayer
    .selectAll("path.arc")
    .data(ownershipArcs(vnodes), (d) => `${d.nodeID}-${d.hash}`);

  arcs.exit().transition().duration(300).attr("opacity", 0).remove();

  // Enter with the real shape/opacity painted synchronously — never rely on
  // a transition tick to make the first paint correct, only to animate
  // *changes* to an arc whose neighbors shifted.
  const arcsEnter = arcs
    .enter()
    .append("path")
    .attr("class", "arc")
    .attr("transform", `translate(${CENTER},${CENTER})`)
    .attr("fill", (d) => colorOf(d.nodeID))
    .attr("opacity", 0.35)
    .attr("d", arcGen);

  arcsEnter
    .merge(arcs)
    .attr("fill", (d) => colorOf(d.nodeID))
    .transition()
    .duration(400)
    .attr("opacity", 0.35)
    .attrTween("d", function (d) {
      const prev = this._prevArc || d;
      this._prevArc = d;
      return (t) => arcGen(d3.interpolate(prev, d)(t));
    });

  const dots = dotLayer
    .selectAll("circle.vnode-dot")
    .data(vnodes, (d) => `${d.nodeID}-${d.hash}`);

  dots.exit().transition().duration(300).attr("r", 0).remove();

  dots
    .enter()
    .append("circle")
    .attr("class", "vnode-dot")
    .attr("r", DOT_RADIUS)
    .attr("cx", (d) => CENTER + ARC_OUTER * Math.sin(angleOf(d.hash)))
    .attr("cy", (d) => CENTER - ARC_OUTER * Math.cos(angleOf(d.hash)))
    .attr("fill", (d) => colorOf(d.nodeID))
    .append("title")
    .text((d) => `${d.nodeID} @ ${d.hash}`);

  renderNodeList(state.nodes);
  renderOwnershipBar(vnodes, state.nodes);
  renderImpact(vnodes);

  prevVnodes = vnodes;
}

function renderNodeList(nodes) {
  const ul = d3.select("#node-list");
  const items = ul.selectAll("li").data(nodes, (d) => d);
  items.exit().remove();
  const entered = items.enter().append("li");
  entered.append("span").attr("class", "swatch");
  entered.append("span").attr("class", "label");
  entered
    .append("button")
    .attr("class", "remove")
    .text("remove")
    .on("click", (event, d) => removeNode(d));

  const merged = entered.merge(items);
  merged.select(".swatch").style("background", (d) => colorOf(d));
  merged.select(".label").text((d) => d);
  merged.select("button.remove").property("disabled", simRunning);
}

function renderOwnershipBar(vnodes, nodes) {
  const bar = d3.select("#ownership-bar");
  if (vnodes.length === 0) {
    bar.html("");
    return;
  }
  const shareByNode = new Map(nodes.map((n) => [n, 0]));
  for (const arc of ownershipArcs(vnodes)) {
    const span = arc.endAngle - arc.startAngle;
    shareByNode.set(arc.nodeID, (shareByNode.get(arc.nodeID) || 0) + span);
  }
  const total = 2 * Math.PI;
  const segments = Array.from(shareByNode, ([nodeID, span]) => ({
    nodeID,
    pct: (span / total) * 100,
  }));

  const sel = bar.selectAll("div.segment").data(segments, (d) => d.nodeID);
  sel.exit().remove();
  sel
    .enter()
    .append("div")
    .attr("class", "segment")
    .merge(sel)
    .style("background", (d) => colorOf(d.nodeID))
    .style("width", (d) => `${d.pct}%`)
    .attr("title", (d) => `${d.nodeID}: ${d.pct.toFixed(1)}%`);
}

function renderImpact(currVnodes) {
  const el = d3.select("#impact");
  if (!prevVnodes || prevVnodes.length === 0 || currVnodes.length === 0) {
    el.text("Add or remove a node to see how many sampled keys move.");
    return;
  }
  let moved = 0;
  for (const hash of sampleHashes) {
    const before = findOwner(prevVnodes, hash);
    const after = findOwner(currVnodes, hash);
    if (before !== after) moved++;
  }
  const pct = ((moved / sampleHashes.length) * 100).toFixed(1);
  const idealPct = (100 / new Set(currVnodes.map((v) => v.nodeID)).size).toFixed(1);
  el.html(
    `<strong>${pct}%</strong> of ${sampleHashes.length} sampled keys moved to a different node.` +
      `<br/>Ideal for consistent hashing with the current node count is roughly <strong>${idealPct}%</strong>.`
  );
}

function addKeyHistory(entry) {
  keyHistory.push(entry);
  if (keyHistory.length > HISTORY_MAX) {
    keyHistory.splice(0, keyHistory.length - HISTORY_MAX);
  }
  renderHistory();
}

function renderHistory() {
  const sel = historyLayer.selectAll("circle.history-dot").data(keyHistory, (d) => d.seq);
  sel.exit().remove();
  const entered = sel.enter().append("circle").attr("class", "history-dot").attr("r", 2.5);
  entered
    .merge(sel)
    .attr("cx", (d) => CENTER + HISTORY_RADIUS * Math.sin(angleOf(d.hash)))
    .attr("cy", (d) => CENTER - HISTORY_RADIUS * Math.cos(angleOf(d.hash)))
    .attr("fill", (d) => colorOf(d.nodeID))
    .attr("opacity", (d, i) => 0.05 + 0.45 * (i / Math.max(keyHistory.length - 1, 1)));
}

function setStatus(text, cls) {
  const el = document.getElementById("conn-status");
  el.textContent = text;
  el.className = `status ${cls}`;
}

function connectSSE() {
  const es = new EventSource("/events");
  es.onopen = () => setStatus("connected", "connected");
  es.onerror = () => setStatus("disconnected — retrying…", "disconnected");
  es.addEventListener("ring", (event) => {
    renderRing(JSON.parse(event.data));
  });
  es.addEventListener("lookup", (event) => {
    const data = JSON.parse(event.data);
    showKeyMarker(data.hash, data.nodeID);
    addKeyHistory(data);
  });
  es.addEventListener("simStatus", (event) => {
    renderSimStatus(JSON.parse(event.data));
  });
}

function renderSimStatus(status) {
  simRunning = status.running;

  const startBtn = document.getElementById("sim-start-btn");
  const stopBtn = document.getElementById("sim-stop-btn");
  const statusEl = document.getElementById("sim-status");
  const nodesNote = document.getElementById("nodes-disabled-note");
  const nodeInput = document.getElementById("node-input");
  const addBtn = document.getElementById("add-node-btn");

  startBtn.disabled = status.running;
  stopBtn.disabled = !status.running;
  nodeInput.disabled = status.running;
  addBtn.disabled = status.running;
  nodesNote.hidden = !status.running;
  d3.select("#node-list").selectAll("button.remove").property("disabled", status.running);

  if (status.running && status.params) {
    statusEl.textContent = `Running — started at ${status.params.startNodes}, ramping to ${status.params.maxNodes} nodes, ${status.params.lookupsPerNodeAdd} lookups/node-add, key range ${status.params.keyRange}.`;
  } else {
    statusEl.textContent = "Not running.";
  }
}

async function addNode() {
  const input = document.getElementById("node-input");
  const nodeID = input.value.trim();
  if (!nodeID) return;
  await fetch("/api/nodes", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ nodeID }),
  });
  input.value = "";
}

async function removeNode(nodeID) {
  await fetch(`/api/nodes/${encodeURIComponent(nodeID)}`, { method: "DELETE" });
}

async function lookupKey() {
  const input = document.getElementById("key-input");
  const key = input.value.trim();
  if (!key) return;
  const res = await fetch(`/api/lookup?key=${encodeURIComponent(key)}`);
  const resultEl = document.getElementById("lookup-result");
  if (!res.ok) {
    resultEl.textContent = await res.text();
    return;
  }
  const data = await res.json();
  resultEl.innerHTML = `key <strong>${data.key}</strong> hashes to <strong>${data.hash}</strong> → node <strong>${data.nodeID}</strong>`;
  showKeyMarker(data.hash, data.nodeID);
}

function showKeyMarker(hash, nodeID) {
  const angle = angleOf(hash);
  const x = CENTER + (ARC_OUTER + 20) * Math.sin(angle);
  const y = CENTER - (ARC_OUTER + 20) * Math.cos(angle);

  const marker = markerLayer
    .selectAll("g.key-marker")
    .data([{ x, y, nodeID }]);

  const entered = marker
    .enter()
    .append("g")
    .attr("class", "key-marker");
  entered.append("line").attr("class", "marker-line");
  entered.append("circle").attr("class", "marker-dot").attr("r", 6);

  const merged = entered.merge(marker);
  merged
    .select(".marker-line")
    .attr("x1", (d) => CENTER + ARC_OUTER * Math.sin(angleOf(hash)))
    .attr("y1", (d) => CENTER - ARC_OUTER * Math.cos(angleOf(hash)))
    .attr("x2", (d) => d.x)
    .attr("y2", (d) => d.y)
    .attr("stroke", (d) => colorOf(d.nodeID))
    .attr("stroke-width", 2);
  merged
    .select(".marker-dot")
    .attr("cx", (d) => d.x)
    .attr("cy", (d) => d.y)
    .attr("fill", (d) => colorOf(d.nodeID))
    .attr("opacity", 1)
    .transition()
    .duration(800)
    .attr("r", 9)
    .transition()
    .duration(800)
    .attr("r", 6);
}

async function startSimulation() {
  const params = {
    startNodes: Number(document.getElementById("sim-start-nodes").value),
    maxNodes: Number(document.getElementById("sim-max-nodes").value),
    keyRange: Number(document.getElementById("sim-key-range").value),
    lookupsPerNodeAdd: Number(document.getElementById("sim-lookups-per-add").value),
    tickMs: Number(document.getElementById("sim-tick-ms").value),
  };
  keyHistory = [];
  renderHistory();
  const res = await fetch("/api/simulate/start", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(params),
  });
  if (!res.ok) {
    document.getElementById("sim-status").textContent = await res.text();
  }
}

async function stopSimulation() {
  await fetch("/api/simulate/stop", { method: "POST" });
}

document.getElementById("sim-start-btn").addEventListener("click", startSimulation);
document.getElementById("sim-stop-btn").addEventListener("click", stopSimulation);

document.getElementById("add-node-btn").addEventListener("click", addNode);
document.getElementById("node-input").addEventListener("keydown", (e) => {
  if (e.key === "Enter") addNode();
});
document.getElementById("lookup-btn").addEventListener("click", lookupKey);
document.getElementById("key-input").addEventListener("keydown", (e) => {
  if (e.key === "Enter") lookupKey();
});

connectSSE();
