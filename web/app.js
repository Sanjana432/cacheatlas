const get = (id) => document.getElementById(id);
const form = get("config");
const trace = get("trace");
const file = get("file");
const load = get("load");
const run = get("run");
const seek = get("seek");
const filter = get("filter");
const canvas = get("sequence");
const context = canvas.getContext("2d");
const pageSize = 10;
const labels = {
  hit: "Hit", compulsory: "Compulsory", capacity: "Capacity", conflict: "Conflict",
};
const colors = {
  hit: "#75c9b4", compulsory: "#eac681", capacity: "#ed9899", conflict: "#ba9bec",
};
const explanation = {
  hit: "The target already holds this block.",
  compulsory: "This is the first access to the block, so it misses in both caches.",
  capacity: "The block was seen before and both caches missed. The fully associative LRU shadow could not retain it at this capacity.",
  conflict: "The target missed and the fully associative LRU shadow hit. The target's set mapping constrained where the block could live.",
};
const format = new Intl.NumberFormat();
const percent = new Intl.NumberFormat(undefined, { style: "percent", maximumFractionDigits: 1 });
let report;
let selected = 0;
let page = 0;

function status(text, error = false) {
  const element = get("status");
  element.textContent = text;
  element.classList.toggle("error", error);
}

async function request(path, options) {
  const response = await fetch(path, options);
  const data = await response.json();
  if (!response.ok) throw new Error(data.error || "The replay could not complete.");
  return data;
}

async function execute(action) {
  const fields = Array.from(form.querySelectorAll("button, select, input, textarea"));
  if (load.disabled) return;
  fields.forEach((field) => { field.disabled = true; });
  try {
    await action();
  } catch (error) {
    status(error.message, true);
  } finally {
    fields.forEach((field) => { field.disabled = false; });
  }
}

function drawTimeline() {
  if (!context || !report) return;
  const { width, height } = canvas.getBoundingClientRect();
  if (width <= 0 || height <= 0) return;
  const ratio = window.devicePixelRatio || 1;
  const pixelWidth = Math.round(width * ratio);
  const pixelHeight = Math.round(height * ratio);
  canvas.width = pixelWidth;
  canvas.height = pixelHeight;

  const row = report.accesses;
  const step = pixelWidth / row.length;
  for (let index = 0; index < row.length; index += 1) {
    const mark = row[index];
    context.fillStyle = colors[mark.outcome];
    const left = Math.round(index * step);
    const right = Math.round((index + 1) * step);
    const gap = step > 4 ? 1 : 0;
    context.fillRect(left, Math.round(pixelHeight * .22), right - left - gap, Math.round(pixelHeight * .53));
  }
  const selectedPixel = Math.round((selected + .5) * step);
  context.fillStyle = "#fff";
  context.fillRect(Math.min(selectedPixel, pixelWidth - ratio * 2), 0, Math.ceil(ratio * 2), pixelHeight);
}

function selectAccess(index) {
  selected = index;
  const access = report.accesses[index];
  const position = format.format(index + 1) + " / " + format.format(report.accesses.length);
  seek.value = String(index + 1);
  seek.setAttribute("aria-valuetext", position + ", " + labels[access.outcome]);
  get("current").textContent = position;
  get("reason").textContent = labels[access.outcome] + ". " + explanation[access.outcome] +
    (access.outcome === "hit" && !access.shadowHit ? " The shadow evicted it during global LRU replacement." : "");
  get("address").textContent = access.address;
  get("block").textContent = access.block;
  get("set-tag").textContent = access.set + " / " + access.tag;
  get("eviction").textContent = access.evictedBlock ?? "None";
  for (const button of get("rows").querySelectorAll("button")) {
    button.setAttribute("aria-current", String(Number(button.dataset.index) === selected));
  }
  drawTimeline();
}

function addCell(row, value, className = "") {
  const field = row.insertCell();
  field.className = className;
  field.textContent = value;
  return field;
}

function renderTable() {
  const mode = filter.value;
  const filtered = report.accesses.map((access, index) => ({ access, index })).filter(({ access }) =>
    mode === "all" || (mode === "miss" && access.outcome !== "hit") || mode === access.outcome
  );
  const rows = get("rows");
  rows.replaceChildren();
  const start = page * pageSize;
  const end = Math.min(start + pageSize, filtered.length);
  for (const { access, index } of filtered.slice(start, end)) {
    const row = rows.insertRow();
    const button = document.createElement("button");
    button.type = "button";
    button.textContent = format.format(index + 1);
    button.setAttribute("aria-label", "Inspect access " + format.format(index + 1));
    button.dataset.index = String(index);
    button.setAttribute("aria-current", String(index === selected));
    button.addEventListener("click", () => selectAccess(index));
    row.insertCell().append(button);
    addCell(row, access.address, "hex");
    addCell(row, access.set);
    const chip = document.createElement("span");
    chip.className = "outcome " + access.outcome;
    chip.textContent = labels[access.outcome];
    row.insertCell().append(chip);
    addCell(row, access.shadowHit ? "Hit" : "Miss");
  }
  if (!filtered.length) addCell(rows.insertRow(), "No matching accesses.").colSpan = 5;
  get("prev").disabled = page === 0;
  get("next").disabled = end >= filtered.length;
  get("page-count").textContent = filtered.length
    ? format.format(start + 1) + "–" + format.format(end) + " of " + format.format(filtered.length)
    : "0 results";
}

function render(result) {
  report = result;
  const total = result.accesses.length;
  const { sets, ways, lineBytes } = result.config;
  get("geometry-result").textContent = sets + " sets × " + ways + " ways × " + lineBytes +
    " bytes per line · " + format.format(sets * ways * lineBytes) + " bytes";
  get("actual").textContent = percent.format(result.counts.hit / total);
  get("shadow").textContent = percent.format(result.shadowHits / total);
  get("total").textContent = format.format(total);
  for (const kind of Object.keys(labels)) {
    get("count-" + kind).textContent = format.format(result.counts[kind]);
  }
  canvas.setAttribute("aria-label", "Timeline of " + total + " accesses. Use the Access slider to inspect individual results.");
  seek.max = total;
  seek.disabled = false;
  filter.disabled = false;
  filter.value = "all";
  page = 0;
  get("details").hidden = false;
  selectAccess(0);
  renderTable();
}

async function replay() {
  status("Replaying trace…");
  const config = {
    sets: Number(get("sets").value),
    ways: get("ways").valueAsNumber,
    lineBytes: Number(get("line").value),
  };
  const result = await request("/api/analyze", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ config, trace: trace.value }),
  });
  render(result);
  status("Replay complete.");
}

async function loadSample() {
  status("Loading example…");
  const example = await request("/api/sample?name=" + encodeURIComponent(get("sample").value));
  file.value = "";
  trace.value = example.trace;
  get("sample-note").textContent = example.description;
  get("sets").value = example.config.sets;
  get("ways").value = example.config.ways;
  get("line").value = example.config.lineBytes;
  await replay();
}

load.addEventListener("click", () => execute(loadSample));
form.addEventListener("submit", (event) => {
  event.preventDefault();
  execute(replay);
});
file.addEventListener("change", () => execute(async () => {
  const chosen = file.files[0];
  if (!chosen) return;
  if (chosen.size > 65536) {
    file.value = "";
    throw new Error("Use a trace smaller than 64 KiB.");
  }
  let content;
  try {
    content = new TextDecoder("utf-8", { fatal: true }).decode(await chosen.arrayBuffer());
  } catch {
    file.value = "";
    throw new Error("Save the trace as UTF-8 text.");
  }
  trace.value = content;
  get("sample-note").textContent = "";
  status("Loaded " + chosen.name + ". Replay to analyze it.");
}));
trace.addEventListener("input", () => { get("sample-note").textContent = ""; });
form.addEventListener("input", (event) => {
  if (event.target === trace || ["sets", "ways", "line"].includes(event.target.id)) {
    status("Replay to apply your changes.");
  }
});
seek.addEventListener("input", () => selectAccess(Number(seek.value) - 1));
canvas.addEventListener("click", (event) => {
  if (!report) return;
  const box = canvas.getBoundingClientRect();
  const index = Math.floor((event.clientX - box.left) / box.width * report.accesses.length);
  selectAccess(Math.max(0, Math.min(report.accesses.length - 1, index)));
});
filter.addEventListener("change", () => { page = 0; renderTable(); });
get("prev").addEventListener("click", () => { page -= 1; renderTable(); });
get("next").addEventListener("click", () => { page += 1; renderTable(); });

if ("ResizeObserver" in window) new ResizeObserver(drawTimeline).observe(canvas);
else window.addEventListener("resize", drawTimeline);
execute(loadSample);
