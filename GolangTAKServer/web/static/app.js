"use strict";

(function () {
  const SECONDS_PER_HOUR = 3600;
  const SECONDS_PER_DAY = 86400;
  // Dates before 1971 are treated as never set, since an unset time reads as the start of 1970.
  const FIRST_REAL_YEAR = 1971;
  const KM_DECIMAL_FROM_METERS = 10000;
  const SQUARE_METERS_PER_HECTARE = 10000;
  const METERS_PER_KM = 1000;
  const UNKNOWN_ALTITUDE_METERS = 9999999;

  // Ports the server uses when the matching setting is empty.
  const DEFAULT_PORT = { federationV1: 9000, federationV2: 9001, callRelay: 3478 };

  // HTTP status the server answers when sign-in is missing or wrong.
  const HTTP_UNAUTHORIZED = 401;

  // Notices stay up longer for errors.
  const TOAST_MS = { error: 8000, normal: 3500 };
  const RECONNECT_MAX_MS = 30000;
  const LIVE_REFRESH_MS = 3000;
  const PAGE_REFRESH_MS = 5000;
  const PERFORMANCE_REFRESH_MS = 4000;
  const COUNT_REFRESH_MS = 10000;
  // Short pauses that let a burst of changes settle before redrawing or reloading.
  const EVENT_BATCH_MS = 400;
  const DOCK_REDRAW_MS = 300;
  const PLUGIN_RELOAD_MS = 800;
  const CERTIFICATE_RELOAD_MS = 4000;
  const JOB_RELOAD_MS = { started: 1500, other: 100, quick: 250 };
  const SHOW_CODES_DELAY_MS = 50;
  // Waiting for a restarted server, checked every RESTART_POLL_MS for up to RESTART_WAIT_MS.
  const RESTART_POLL_MS = 1500;
  const RESTART_WAIT_MS = 60000;
  const LOG_RECONNECT_MS = 2000;
  const MAX_LOG_LINES = 3000;

  // Calls ring for this long and beep on this beat.
  const CALL_RING_MS = 45000;
  const CALL_BEEP_EVERY_MS = 1500;
  const CALL_BEEP_SECONDS = 0.4;
  const CALL_ID_BYTES = 12;

  // Sizes in pixels.
  const ICON_SIZE_PX = { default: 28, toolbar: 18 };
  const MARK_SIZE_PX = { signIn: 40 };
  // Windows at least this wide show the sections in the top bar instead of the slide-out menu.
  const TOP_NAV_MIN_WIDTH_PX = 1000;
  const MIN_MENU_HEIGHT_PX = 120;
  // Section menus open after the mouse rests on a tab this long, and close this long after it leaves.
  const MENU_HOVER_OPEN_MS = 120;
  const MENU_HOVER_CLOSE_MS = 300;
  const MENU_MARGIN_PX = 8;
  const CHART_WIDTH_PX = { min: 240, fallback: 600 };
  const TIP_OFFSET_PX = 12;
  const SCROLL_SLACK_PX = 30;
  // The dock opens beside the map on screens at least this wide.
  const WIDE_SCREEN_PX = 1100;
  const STREET_ZOOM = 14;
  const MAX_FIT_ZOOM = 15;
  const LOW_BATTERY_PERCENT = 20;
  // Usage in percent that turns a meter amber or red.
  const METER_WARN_PERCENT = 75;
  const METER_BAD_PERCENT = 90;
  const CHART_HEADROOM = 1.15;
  // Times read as minutes and seconds ago up to this many seconds.
  const SHOW_SECONDS_UNTIL = 120;
  // The time of day starts at this character in an ISO timestamp.
  const TIME_OF_DAY_INDEX = 11;
  const LAST_HOUR = 23;

  // Live video keeps a short buffer, jumps ahead when it falls too far behind, and trims what it has played.
  const VIDEO_MAX_LAG_SECONDS = 3;
  const VIDEO_CATCH_UP_SECONDS = 0.5;
  const VIDEO_KEEP_SECONDS = 20;

  // Set once a blocked save has been reported, so the warning shows only once.
  let storageWarned = false;

  // Copies settings saved under the old name prefix.
  try {
    for (const k of ["lang", "theme", "map-style", "map-symbols"]) {
      const old = localStorage.getItem("golangtak-" + k);
      if (old !== null) {
        if (localStorage.getItem("golangtakserver-" + k) === null) localStorage.setItem("golangtakserver-" + k, old);
        localStorage.removeItem("golangtak-" + k);
      }
    }
  } catch (e) {
    // Nothing to copy when the browser blocks storage.
  }
  const S = {
    me: null,
    csrf: "",
    events: new Map(),
    chats: [],
    listeners: new Set(),
    keep: new Set(),
    stopOps: null,
    ws: null,
    wsDelay: 1000,
    cleanup: null,
    page: "",
    modals: new Set(),
  };

  const root = document.getElementById("app");

  // Languages of NATO members and partners, listed by their own names in Latin, Greek, Cyrillic, Japanese and Korean order.
  const LANGS = [
    ["cs", "Čeština"],
    ["cnr", "Crnogorski"],
    ["da", "Dansk"],
    ["de", "Deutsch"],
    ["et", "Eesti"],
    ["en", "English"],
    ["es", "Español"],
    ["fr", "Français"],
    ["hr", "Hrvatski"],
    ["is", "Íslenska"],
    ["it", "Italiano"],
    ["lv", "Latviešu"],
    ["lb", "Lëtzebuergesch"],
    ["lt", "Lietuvių"],
    ["hu", "Magyar"],
    ["nl", "Nederlands"],
    ["nb", "Norsk bokmål"],
    ["pl", "Polski"],
    ["pt", "Português"],
    ["ro", "Română"],
    ["sq", "Shqip"],
    ["sk", "Slovenčina"],
    ["sl", "Slovenščina"],
    ["fi", "Suomi"],
    ["sv", "Svenska"],
    ["tr", "Türkçe"],
    ["el", "Ελληνικά"],
    ["bg", "Български"],
    ["mk", "Македонски"],
    ["uk", "Українська"],
    ["ja", "日本語"],
    ["ko", "한국어"],
  ];
  // Browser language tags that mean one of the languages above.
  const LANG_ALIASES = { no: "nb", nn: "nb", "sr-me": "cnr", "sr-latn-me": "cnr" };
  let DICT = null;
  let PATTERNS = [];
  let LANG = "en";

  // Fills each {n} and {x} in the translation from the same kind of value in the English text, so word order can change.
  function fillPattern(k) {
    for (const [re, out, kinds] of PATTERNS) {
      const m = re.exec(k);
      if (!m) continue;
      const values = { "{n}": [], "{x}": [] };
      kinds.forEach((kind, i) => values[kind].push(m[i + 1]));
      return out.replace(/\{[nx]\}/g, (kind) => values[kind].shift());
    }
    return "";
  }

  function TR(s) {
    if (!DICT || typeof s !== "string") return s;
    const k = s.trim();
    const v = k && (DICT[k] || fillPattern(k));
    if (!v) return s;
    if (k === s) return v;
    const at = s.indexOf(k);
    return s.slice(0, at) + v + s.slice(at + k.length);
  }

  function pickLang() {
    let want = stored("lang", "");
    if (!want) {
      for (const l of navigator.languages || [navigator.language || "en"]) {
        const tag = String(l).toLowerCase();
        const base = tag.split("-")[0];
        const code = LANG_ALIASES[tag] || LANG_ALIASES[base] || base;
        if (LANGS.some((x) => x[0] === code)) {
          want = code;
          break;
        }
      }
    }
    return LANGS.some((x) => x[0] === want) ? want : "en";
  }

  async function loadLang() {
    if (DICT || LANG !== "en") return;
    LANG = pickLang();
    document.documentElement.lang = LANG;
    if (LANG === "en") return;
    try {
      const r = await fetch("/assets/i18n/" + LANG + ".json", { cache: "no-cache" });
      if (r.ok) DICT = await r.json();
      const esc = (x) => x.replace(/[.*+?^$()|[\]\\]/g, (c) => "\\" + c);
      PATTERNS = Object.keys(DICT || {})
        .filter((k) => /\{[nx]\}/.test(k))
        .sort((a, b) => b.length - a.length)
        .map((k) => [
          // nosemgrep -- keys come from the bundled translation files and are escaped
          new RegExp(
            "^" +
              k
                .split(/(\{[nx]\})/)
                .map((p) => {
                  if (p === "{n}") return "(-?\\d[\\d.,]*)";
                  if (p === "{x}") return "(.+?)";
                  return esc(p);
                })
                .join("") +
              "$",
          ),
          DICT[k],
          k.match(/\{[nx]\}/g),
        ]);
    } catch (e) {
      console.warn("skipped the translation patterns", e);
    }
  }

  function langSelect(id) {
    const sel = select(id, LANGS, LANG);
    sel.setAttribute("aria-label", TR("Language"));
    sel.addEventListener("change", () => {
      store("lang", sel.value);
      location.reload();
    });
    return sel;
  }

  function h(tag, attrs, ...kids) {
    const el = document.createElement(tag);
    const literal = tag === "pre" || tag === "code" || tag === "textarea";
    let value;
    if (attrs) {
      for (let [k, v] of Object.entries(attrs)) {
        if (v === undefined || v === null || v === false) continue;
        if (k === "placeholder" || k === "title" || k === "aria-label") v = TR(v);
        if (k === "class") el.className = v;
        else if (k === "value") value = v;
        else if (k.startsWith("on") && typeof v === "function") el.addEventListener(k.slice(2), v);
        else if (
          k === "checked" ||
          k === "selected" ||
          k === "disabled" ||
          k === "multiple" ||
          k === "required" ||
          k === "readOnly"
        )
          el[k] = !!v;
        else el.setAttribute(k, v === true ? "" : String(v));
      }
    }
    for (const kid of kids.flat(Infinity)) {
      if (kid === undefined || kid === null || kid === false) continue;
      if (kid instanceof Node) el.append(kid);
      else if (typeof kid === "string" && !literal) el.append(TR(kid));
      else el.append(String(kid));
    }
    if (value !== undefined) el.value = value;
    return el;
  }

  // Appends the children that are present, skipping null, undefined and false the way h() does.
  function appendPresent(parent, ...kids) {
    parent.append(...kids.flat(Infinity).filter((kid) => kid !== null && kid !== undefined && kid !== false));
    return parent;
  }

  function clear(el) {
    while (el.firstChild) el.removeChild(el.firstChild);
    return el;
  }

  async function api(method, path, body) {
    const opt = { method: method, headers: { "X-Requested-With": "GolangTAKServer" }, credentials: "same-origin" };
    if (S.csrf && method !== "GET") opt.headers["X-CSRF-Token"] = S.csrf;
    if (body instanceof Blob) {
      opt.body = body;
      opt.headers["Content-Type"] = body.type || "application/octet-stream";
    } else if (body !== undefined) {
      opt.headers["Content-Type"] = "application/json";
      opt.body = JSON.stringify(body);
    }
    let res;
    try {
      res = await fetch(path, opt);
    } catch (e) {
      throw new Error("The server did not respond. Check that it is running.");
    }
    const text = await res.text();
    let data = null;
    try {
      data = text ? JSON.parse(text) : null;
    } catch (e) {
      data = text;
    }
    if (res.status === HTTP_UNAUTHORIZED && !/^\/api\/(login|me\/password|password|register)/.test(path)) {
      S.me = null;
      showLogin();
      throw new Error("Please sign in again.");
    }
    if (!res.ok) {
      const msg =
        (data && data.error) || (typeof data === "string" && data.trim()) || res.statusText || "Request failed";
      const error = new Error(msg);
      error.status = res.status;
      throw error;
    }
    return data;
  }

  // Records whose entries can be taken out, so they are sent as a whole like lists.
  const SENT_WHOLE = new Set(["groupSets"]);

  const isRecord = (value) => value !== null && typeof value === "object" && !Array.isArray(value);
  const isPart = (name, value) => isRecord(value) && !SENT_WHOLE.has(name);
  const isUnset = (value) => !value || (Array.isArray(value) && !value.length);
  const isSame = (a, b) => (isUnset(a) && isUnset(b)) || JSON.stringify(a) === JSON.stringify(b);

  /** Returns the parts of a record that are different from what the page loaded. */
  function differences(loaded, next) {
    const changes = {};
    for (const [name, value] of Object.entries(next)) {
      const before = (loaded || {})[name];
      if (isPart(name, value)) {
        const inner = differences(before, value);
        if (Object.keys(inner).length) changes[name] = inner;
      } else if (!isSame(before, value)) {
        changes[name] = value;
      }
    }
    return changes;
  }

  /** Returns each list that is going to be replaced as the page loaded it, by its place in the record. */
  function replacedLists(loaded, changes, place = "") {
    const lists = {};
    for (const [name, value] of Object.entries(changes)) {
      const before = (loaded || {})[name];
      if (isPart(name, value)) Object.assign(lists, replacedLists(before, value, place + name + "."));
      else if (Array.isArray(value) || isRecord(value)) lists[place + name] = before ?? null;
    }
    return lists;
  }

  /** Returns what the page loaded with the saved parts as the server has them now. */
  function withSaved(loaded, changes, now) {
    const next = { ...loaded };
    for (const [name, value] of Object.entries(changes)) {
      const current = (now || {})[name];
      next[name] = isPart(name, value) ? withSaved(next[name], value, current) : current;
    }
    return next;
  }

  /** Returns a function that saves only what the page changed, so that another administrator's change stays. */
  function saverOf(path, loaded) {
    return async (next) => {
      const changes = differences(loaded, next);
      const answer = await api("PATCH", path, { seen: replacedLists(loaded, changes), changes });
      loaded = withSaved(loaded, changes, await api("GET", path));
      return answer;
    };
  }

  function toast(msg, err) {
    let box = document.getElementById("toast");
    if (!box) {
      box = h("div", { id: "toast" });
      document.body.append(box);
    }
    const t = h("div", { class: err ? "err" : "" }, msg);
    box.append(t);
    setTimeout(() => t.remove(), err ? TOAST_MS.error : TOAST_MS.normal);
  }

  function fail(e) {
    toast(e && e.message ? e.message : String(e), true);
  }

  function pad(n) {
    return String(n).padStart(2, "0");
  }

  function fmtTime(v) {
    if (!v) return "-";
    const d = new Date(v);
    if (isNaN(d) || d.getFullYear() < FIRST_REAL_YEAR) return "-";
    return (
      d.getFullYear() +
      "-" +
      pad(d.getMonth() + 1) +
      "-" +
      pad(d.getDate()) +
      " " +
      pad(d.getHours()) +
      ":" +
      pad(d.getMinutes()) +
      ":" +
      pad(d.getSeconds())
    );
  }

  function fmtDate(v) {
    const t = fmtTime(v);
    return t === "-" ? t : t.slice(0, 10);
  }

  function fmtAgo(v) {
    if (!v) return "-";
    const d = new Date(v);
    if (isNaN(d) || d.getFullYear() < FIRST_REAL_YEAR) return "never";
    const s = Math.round((Date.now() - d.getTime()) / 1000);
    if (s < 5) return "now";
    if (s < 60) return s + "s ago";
    if (s < 3600) return Math.floor(s / 60) + "m ago";
    if (s < SECONDS_PER_DAY) return Math.floor(s / SECONDS_PER_HOUR) + "h ago";
    return Math.floor(s / SECONDS_PER_DAY) + "d ago";
  }

  function fmtDuration(sec) {
    sec = Math.max(0, Math.floor(sec));
    const d = Math.floor(sec / SECONDS_PER_DAY),
      hh = Math.floor((sec % SECONDS_PER_DAY) / SECONDS_PER_HOUR),
      m = Math.floor((sec % 3600) / 60);
    if (d) return d + "d " + hh + "h";
    if (hh) return hh + "h " + m + "m";
    return m + "m " + (sec % 60) + "s";
  }

  function fmtBytes(n) {
    n = Number(n) || 0;
    const u = ["B", "KB", "MB", "GB", "TB"];
    let i = 0;
    while (n >= 1024 && i < u.length - 1) {
      n /= 1024;
      i++;
    }
    return (i ? n.toFixed(1) : n) + " " + u[i];
  }

  function fmtCoord(lat, lon) {
    if (!Number.isFinite(lat) || !Number.isFinite(lon)) return "-";
    return lat.toFixed(5) + ", " + lon.toFixed(5);
  }

  const WGS84_RADIUS = 6378137;
  const WGS84_FLATTENING = 1 / 298.257223563;
  const UTM_SCALE = 0.9996;

  /* eslint-disable no-magic-numbers -- UTM and MGRS use the standard grid formulas, offsets and zone exceptions. */
  // Distance in meters along the meridian from the equator to latitude phi.
  function meridianArc(phi, e2) {
    const e4 = e2 * e2;
    const e6 = e4 * e2;
    const c0 = 1 - e2 / 4 - (3 * e4) / 64 - (5 * e6) / 256;
    const c2 = (3 * e2) / 8 + (3 * e4) / 32 + (45 * e6) / 1024;
    const c4 = (15 * e4) / 256 + (45 * e6) / 1024;
    const c6 = (35 * e6) / 3072;
    return WGS84_RADIUS * (c0 * phi - c2 * Math.sin(2 * phi) + c4 * Math.sin(4 * phi) - c6 * Math.sin(6 * phi));
  }

  function toMGRS(lat, lon) {
    if (!Number.isFinite(lat) || !Number.isFinite(lon) || lat < -80 || lat > 84) return "";
    lon = ((((lon + 180) % 360) + 360) % 360) - 180;
    let zone = Math.min(60, Math.floor((lon + 180) / 6) + 1);
    if (lat >= 56 && lat < 64 && lon >= 3 && lon < 12) zone = 32;
    if (lat >= 72) {
      if (lon >= 0 && lon < 9) zone = 31;
      else if (lon >= 9 && lon < 21) zone = 33;
      else if (lon >= 21 && lon < 33) zone = 35;
      else if (lon >= 33 && lon < 42) zone = 37;
    }
    const e2 = WGS84_FLATTENING * (2 - WGS84_FLATTENING);
    const ep2 = e2 / (1 - e2);
    const phi = (lat * Math.PI) / 180;
    const centralMeridian = (zone - 1) * 6 - 177;
    const dl = ((lon - centralMeridian) * Math.PI) / 180;
    const sinPhi = Math.sin(phi);
    const cosPhi = Math.cos(phi);
    const n = WGS84_RADIUS / Math.sqrt(1 - e2 * sinPhi * sinPhi);
    const t = Math.tan(phi) ** 2;
    const c = ep2 * cosPhi * cosPhi;
    const A = cosPhi * dl;
    const eastSeries = A + ((1 - t + c) * A ** 3) / 6 + ((5 - 18 * t + t * t + 72 * c - 58 * ep2) * A ** 5) / 120;
    const northSeries =
      (A * A) / 2 +
      ((5 - t + 9 * c + 4 * c * c) * A ** 4) / 24 +
      ((61 - 58 * t + t * t + 600 * c - 330 * ep2) * A ** 6) / 720;
    const east = UTM_SCALE * n * eastSeries + 500000;
    let north = UTM_SCALE * (meridianArc(phi, e2) + n * Math.tan(phi) * northSeries);
    if (lat < 0) north += 10000000;
    const band = "CDEFGHJKLMNPQRSTUVWXX"[Math.floor((lat + 80) / 8)];
    const set = (zone - 1) % 6;
    const col = ["ABCDEFGH", "JKLMNPQR", "STUVWXYZ"][set % 3][Math.floor(east / 100000) - 1] || "?";
    const row = "ABCDEFGHJKLMNPQRSTUV"[(Math.floor(north / 100000) + (set % 2 ? 5 : 0)) % 20];
    const five = (v) => String(Math.floor(v % 100000)).padStart(5, "0");
    return zone + band + " " + col + row + " " + five(east) + " " + five(north);
  }
  /* eslint-enable no-magic-numbers */

  function joined(v) {
    return (v || []).join(", ") || "-";
  }

  function splitList(s) {
    return String(s || "")
      .split(",")
      .map((x) => x.trim())
      .filter(Boolean);
  }

  function enc(s) {
    return encodeURIComponent(s);
  }

  function qrImg(text) {
    return h("img", { src: "/api/qr?format=png&data=" + enc(text), alt: "QR code", width: 240, height: 240 });
  }

  function table(cols, rows, empty, onRow) {
    if (!rows.length) return h("div", { class: "empty" }, empty || "Nothing here yet.");
    return h(
      "div",
      { class: "table-wrap" },
      h(
        "table",
        null,
        h(
          "thead",
          null,
          h(
            "tr",
            null,
            cols.map((c) => h("th", { class: c.cls }, c.title)),
          ),
        ),
        h(
          "tbody",
          null,
          rows.map((r) =>
            h(
              "tr",
              {
                class: onRow ? "click" : "",
                onclick: onRow
                  ? (ev) => {
                      if (ev.target.closest("button,a,input,select")) return;
                      onRow(r);
                    }
                  : null,
              },
              cols.map((c) => {
                const v = c.render ? c.render(r) : r[c.key];
                return h("td", { class: c.cls }, v === undefined || v === null || v === "" ? "-" : v);
              }),
            ),
          ),
        ),
      ),
    );
  }

  function kv(pairs) {
    return h(
      "dl",
      { class: "kv" },
      pairs
        .filter(Boolean)
        .map(([k, v]) => [h("dt", null, k), h("dd", null, v === undefined || v === null || v === "" ? "-" : v)]),
    );
  }

  function btn(label, onclick, cls, ic) {
    return h(
      "button",
      { type: "button", class: cls || "", onclick: onclick },
      ic ? icon(ic, 16) : null,
      ic ? h("span", { class: "bl" }, label) : label,
    );
  }

  function linkBtn(label, href, cls, ic) {
    return h("a", { class: "button" + (cls ? " " + cls : ""), href: href }, ic ? icon(ic, 16) : null, label);
  }

  // Opens a dialog, and calls onClose however it is closed.
  function modal(title, body, actions, onClose) {
    const back = h("div", { class: "modal-back" });
    const close = () => {
      back.remove();
      document.removeEventListener("keydown", onKey);
      S.modals.delete(close);
      if (onClose) onClose();
    };
    const onKey = (ev) => {
      if (ev.key === "Escape") close();
    };
    S.modals.add(close);
    document.addEventListener("keydown", onKey);
    back.addEventListener("mousedown", (ev) => {
      if (ev.target === back) close();
    });
    const buttons = h("div", { class: "buttons" });
    const box = h("div", { class: "modal", role: "dialog", "aria-modal": "true" }, h("h2", null, title), body, buttons);
    for (const a of actions || [{ label: "Close" }]) {
      buttons.append(
        btn(
          a.label,
          async () => {
            if (!a.run) return close();
            try {
              const keep = await a.run();
              if (keep !== true) close();
            } catch (e) {
              fail(e);
            }
          },
          [a.primary ? "primary" : "", a.left ? "left" : ""].join(" ").trim(),
        ),
      );
    }
    back.append(box);
    document.body.append(back);
    const first = box.querySelector("input,select,textarea");
    if (first) first.focus();
    return close;
  }

  function confirmAction(title, text, label, run) {
    modal(title, h("p", null, text), [{ label: "Cancel" }, { label: label || "Confirm", primary: true, run: run }]);
  }

  function pageHead(main, title, lead, ...actions) {
    const acts = actions.flat().filter(Boolean);
    main.append(
      h(
        "div",
        { class: "page-head" },
        h("div", { class: "text" }, h("h1", null, title), lead ? h("p", { class: "lead" }, lead) : null),
        acts.length ? h("div", { class: "page-actions" }, acts) : null,
      ),
    );
  }

  function go(hash) {
    return () => {
      location.hash = hash;
    };
  }

  function searchBox(box, placeholder) {
    const q = h("input", {
      type: "search",
      placeholder: placeholder || "Filter",
      "aria-label": placeholder || "Filter",
      autocomplete: "off",
    });
    const apply = () => {
      const f = q.value.trim().toLowerCase();
      for (const tr of box.querySelectorAll("tbody tr"))
        tr.style.display = !f || tr.textContent.toLowerCase().includes(f) ? "" : "none";
    };
    q.addEventListener("input", apply);
    return { el: q, apply: apply };
  }

  function field(label, input, hint) {
    const target = input.id ? input : input.querySelector && input.querySelector("input,select,textarea");
    return [
      h("label", { for: target && target.id ? target.id : undefined }, label),
      h("div", null, input, hint ? h("div", { class: "hint" }, hint) : null),
    ];
  }

  function input(id, value, attrs) {
    return h(
      "input",
      Object.assign({ id: id, value: value === undefined || value === null ? "" : value }, attrs || {}),
    );
  }

  function checkbox(id, checked, label) {
    return h(
      "label",
      { class: "check" },
      h("input", { type: "checkbox", id: id, checked: !!checked }),
      h("span", null, label || ""),
    );
  }

  function select(id, options, value) {
    return h(
      "select",
      { id: id },
      options.map((o) => {
        const [v, t] = Array.isArray(o) ? o : [o, o];
        return h("option", { value: v, selected: String(v) === String(value) }, t);
      }),
    );
  }

  function val(form, id) {
    const el = form.querySelector("#" + id);
    if (!el) return undefined;
    if (el.type === "checkbox") return el.checked;
    return el.value.trim();
  }

  function num(form, id) {
    const v = Number(val(form, id));
    return Number.isFinite(v) ? v : 0;
  }

  function copyButton(text, label) {
    return btn(label || "Copy", () => copy(text), "small", "copy");
  }

  function copy(text) {
    if (navigator.clipboard && window.isSecureContext) {
      navigator.clipboard.writeText(text).then(
        () => toast("Copied"),
        () => toast("Copy failed", true),
      );
      return;
    }
    const t = h("textarea", { style: "position:fixed;opacity:0" });
    t.value = text;
    document.body.append(t);
    t.select();
    try {
      document.execCommand("copy");
      toast("Copied");
    } catch (e) {
      toast("Copy failed", true);
    }
    t.remove();
  }

  function theme() {
    const t = stored("theme", "auto");
    if (t === "auto") document.documentElement.removeAttribute("data-theme");
    else document.documentElement.setAttribute("data-theme", t);
    return t;
  }

  function setTheme(t) {
    store("theme", t);
    theme();
  }

  function alertName(type) {
    const names = {
      "b-a-o-tbl": "911 alert",
      "b-a-o-pan": "Ring the bell",
      "b-a-o-opn": "Troops in contact",
      "b-a-o-c": "Custom alert",
      "b-a-g": "Geofence breach",
    };
    return names[type] || type;
  }

  function isLive(v) {
    return v.active || !v.stale || new Date(v.stale).getTime() > Date.now();
  }

  function geoDist(a, b) {
    const r = 6371008.8,
      rad = Math.PI / 180;
    const dLat = (b[0] - a[0]) * rad,
      dLon = (b[1] - a[1]) * rad;
    const x = Math.sin(dLat / 2) ** 2 + Math.cos(a[0] * rad) * Math.cos(b[0] * rad) * Math.sin(dLon / 2) ** 2;
    return 2 * r * Math.asin(Math.sqrt(x));
  }

  function fmtDist(m) {
    if (m < 1000) return Math.round(m) + " m";
    return (m / 1000).toFixed(m >= KM_DECIMAL_FROM_METERS ? 1 : 2) + " km";
  }

  // The call relay port the settings form shows, where a stored 0 means 3478 and below 0 means off.
  function turnPortForForm(stored) {
    if (stored < 0) return 0;
    return stored || DEFAULT_PORT.callRelay;
  }

  // The call relay port to store from the form, where 0 turns the relay off and 3478 is saved as the default.
  function turnPortFromForm(port) {
    if (port === 0) return -1;
    if (port === DEFAULT_PORT.callRelay) return 0;
    return port;
  }

  function geoArea(pts) {
    const r = 6371008.8,
      rad = Math.PI / 180;
    let sum = 0;
    for (let i = 0; i < pts.length; i++) {
      const a = pts[i],
        b = pts[(i + 1) % pts.length];
      sum += (b[1] - a[1]) * rad * (2 + Math.sin(a[0] * rad) + Math.sin(b[0] * rad));
    }
    return Math.abs((sum * r * r) / 2);
  }

  const SQUARE_METERS_PER_ACRE = 4046.8564224;

  function fmtArea(m2) {
    const acres = m2 / SQUARE_METERS_PER_ACRE,
      ha = m2 / SQUARE_METERS_PER_HECTARE;
    if (ha < 1) return Math.round(m2).toLocaleString() + " m² (" + acres.toFixed(2) + " acres)";
    return (
      (ha < 100 ? ha.toFixed(2) : Math.round(ha).toLocaleString()) +
      " ha (" +
      (acres < 100 ? acres.toFixed(1) : Math.round(acres).toLocaleString()) +
      " acres)"
    );
  }

  const SHAPE_NAMES = {
    route: "Route",
    "range-bearing": "Range and bearing",
    rectangle: "Rectangle",
    polygon: "Polygon",
    freehand: "Freehand",
    line: "Line",
  };
  const NORTH_NAMES = { magnetic: "magnetic", grid: "grid" };

  function shapeRows(v) {
    const sh = v.shape;
    if (!sh) return [];
    if (sh.kind === "ellipse")
      return [
        ["Shape", "Ellipse"],
        ["Length", fmtDist(sh.radius * 2)],
        ["Width", fmtDist(sh.minor * 2)],
        ["Area", fmtArea(Math.PI * sh.radius * sh.minor)],
      ];
    if (sh.radius)
      return [
        ["Shape", sh.kind === "range-ring" ? "Range ring" : "Circle"],
        ["Radius", fmtDist(sh.radius)],
        ["Area", fmtArea(Math.PI * sh.radius * sh.radius)],
      ];
    const lines = sh.lines && sh.lines.length ? sh.lines : [sh.points || []];
    let len = 0;
    for (const line of lines) {
      for (let i = 1; i < line.length; i++) len += geoDist(line[i - 1], line[i]);
      if (sh.closed && line.length > 2) len += geoDist(line[line.length - 1], line[0]);
    }
    const pts = lines[0];
    const pointCount = lines.reduce((sum, line) => sum + line.length, 0);
    const rows = [
      ["Shape", SHAPE_NAMES[sh.kind] || (sh.closed ? "Area" : "Line")],
      [sh.route ? "Waypoints" : "Points", String(pointCount)],
      [sh.closed ? "Perimeter" : "Length", fmtDist(len)],
    ];
    if (sh.closed && pts.length > 2) rows.push(["Area", fmtArea(geoArea(pts))]);
    if (sh.kind === "range-bearing") {
      const shown = Number.isFinite(sh.shownBearing) ? sh.shownBearing : sh.bearing;
      rows.push(["Bearing", Math.round(shown) + "° " + TR(NORTH_NAMES[sh.northRef] || "true")]);
    }
    return rows;
  }

  const MEDEVAC_FIELDS = [
    ["title", "Title"],
    ["freq", "Line 1, frequency"],
    ["urgent", "Line 3, urgent"],
    ["urgent_surgical", "Line 3, urgent surgical"],
    ["priority", "Line 3, priority"],
    ["routine", "Line 3, routine"],
    ["convenience", "Line 3, convenience"],
    ["equipment_none", "Line 4, no equipment"],
    ["hoist", "Line 4, hoist"],
    ["extraction_equipment", "Line 4, extraction"],
    ["ventilator", "Line 4, ventilator"],
    ["equipment_other", "Line 4, other"],
    ["equipment_detail", "Line 4, detail"],
    ["litter", "Line 5, litter"],
    ["ambulatory", "Line 5, ambulatory"],
    ["security", "Line 6, security"],
    ["hlz_marking", "Line 7, marking"],
    ["hlz_remarks", "Line 7, marking remarks"],
    ["us_military", "Line 8, US military"],
    ["us_civilian", "Line 8, US civilian"],
    ["nonus_military", "Line 8, non-US military"],
    ["nonus_civilian", "Line 8, non-US civilian"],
    ["epw", "Line 8, EPW"],
    ["child", "Line 8, child"],
    ["terrain_none", "Line 9, no obstacles"],
    ["terrain_slope", "Line 9, slope"],
    ["terrain_rough", "Line 9, rough"],
    ["terrain_loose", "Line 9, loose"],
    ["terrain_other", "Line 9, other"],
    ["terrain_other_detail", "Line 9, detail"],
    ["obstacles", "Obstacles"],
    ["winds_are_from", "Winds from"],
    ["friendlies", "Friendlies"],
    ["enemy", "Enemy"],
    ["medline_remarks", "Remarks"],
  ];

  function medevacRows(md) {
    if (!md) return [];
    const security = {
      0: "No enemy troops",
      1: "Possible enemy troops",
      2: "Enemy troops in area",
      3: "Enemy troops, armed escort required",
    };
    const marking = { 0: "Panels", 1: "Pyrotechnic", 2: "Smoke", 3: "None", 4: "Other" };
    const rows = [];
    for (const [k, label] of MEDEVAC_FIELDS) {
      let val = md[k];
      if (val === undefined || val === "" || val === "0" || val === "false") continue;
      if (k === "security") val = security[val] || val;
      if (k === "hlz_marking") val = marking[val] || val;
      if (val === "true") val = "Yes";
      rows.push([label, val]);
    }
    for (const [k, val] of Object.entries(md))
      if (k.startsWith("zmist")) rows.push(["ZMIST " + k.slice(5).replace("_", " "), val]);
    const known = new Set(MEDEVAC_FIELDS.map((f) => f[0]).concat(["casevac"]));
    for (const [k, val] of Object.entries(md))
      if (!known.has(k) && !k.startsWith("zmist") && val !== "0" && val !== "false")
        rows.push([k.replace(/_/g, " "), val === "true" ? "Yes" : val]);
    return rows.length ? [["Report", "CasEvac 9-line"], ...rows] : [];
  }

  function repeatedList() {
    const box = h("div", { class: "full" }, h("p", { class: "muted small" }, "Loading..."));
    const load = async () => {
      const list = await api("GET", "/api/repeated");
      S.repeated = new Set(list.map((r) => r.uid));
      clear(box).append(
        h(
          "p",
          { class: "muted small" },
          "Objects sent to every device when it connects and again every minute, like FreeTAKServer repeated messages. Choose an object on the map and select Repeat to add one.",
        ),
        table(
          [
            { title: "Name", render: (r) => h("b", null, r.callsign || r.uid) },
            { title: "Type", render: (r) => h("span", { class: "mono small" }, r.type) },
            { title: "Added by", render: (r) => r.creator || "-" },
            { title: "Since", cls: "nowrap", render: (r) => fmtAgo(r.created) },
            {
              title: "",
              cls: "actions",
              render: (r) =>
                btn("Stop repeating", () =>
                  api("DELETE", "/api/repeated/" + enc(r.uid))
                    .then(load)
                    .catch(fail),
                ),
            },
          ],
          list,
          "Nothing is being repeated.",
        ),
      );
    };
    load().catch(fail);
    return box;
  }

  function emergencies() {
    const out = [];
    for (const v of S.events.values()) {
      if (v.type && v.type.startsWith("b-a-") && v.type !== "b-a-o-can" && isLive(v)) out.push(v);
    }
    return out;
  }

  function alertSender(v) {
    if (v.parent) return v.parent;
    const m = /^(.+)-9-1-1$/.exec(v.uid || "");
    return m ? m[1] : "";
  }

  function alertsBySender() {
    const out = new Map();
    for (const v of emergencies()) {
      const from = alertSender(v);
      if (from && (!out.has(from) || out.get(from).time < v.time)) out.set(from, v);
    }
    return out;
  }

  async function refreshEvents() {
    try {
      const list = await api("GET", "/api/cot/latest");
      S.events.clear();
      for (const v of list) S.events.set(v.uid, v);
      notify({ refresh: true });
    } catch (e) {
      console.warn("could not load the latest positions", e);
    }
  }

  function notify(v) {
    for (const fn of [...S.keep, ...S.listeners]) {
      try {
        fn(v);
      } catch (e) {
        console.error("a page listener failed", e);
      }
    }
    updateAlert();
  }

  let refreshTimer = null;

  function onStream(v) {
    if (!v || !v.type) return;
    if (v.type === "t-x-c-t" || v.type === "t-x-c-t-r") return;
    if (v.type === "t-x-d-d" || v.type === "b-a-o-can") {
      clearTimeout(refreshTimer);
      refreshTimer = setTimeout(refreshEvents, EVENT_BATCH_MS);
    }
    if (v.type.startsWith("b-t-f")) {
      S.chats.push(v);
      if (S.chats.length > 1000) S.chats.splice(0, S.chats.length - 1000);
    } else if (!v.type.startsWith("t-")) {
      S.events.set(v.uid, v);
    }
    notify(v);
  }

  function connectStream() {
    if (S.ws || !S.me) return;
    const proto = location.protocol === "https:" ? "wss://" : "ws://"; // nosemgrep -- follows the scheme the page was loaded with
    let ws;
    try {
      ws = new WebSocket(proto + location.host + "/api/stream");
    } catch (e) {
      return;
    }
    S.ws = ws;
    ws.onopen = () => {
      S.wsDelay = 1000;
      setLive(true);
      refreshEvents();
    };
    ws.onmessage = (ev) => {
      try {
        onStream(JSON.parse(ev.data));
      } catch (e) {
        console.warn("ignored a stream message that was not JSON", e);
      }
    };
    ws.onclose = () => {
      S.ws = null;
      setLive(false);
      if (!S.me) return;
      setTimeout(connectStream, S.wsDelay);
      S.wsDelay = Math.min(S.wsDelay * 2, RECONNECT_MAX_MS);
    };
  }

  function disconnectStream() {
    if (S.ws) {
      const ws = S.ws;
      S.ws = null;
      ws.onclose = null;
      ws.close();
    }
  }

  const CALL = {
    ws: null,
    id: "",
    ice: [],
    online: [],
    room: "",
    // Counts the calls started or answered, so that a camera which opens too late is let go of.
    attempt: 0,
    peers: new Map(),
    local: null,
    video: true,
    ringing: null,
    overlay: null,
    delay: 1000,
    camOff: false,
    micOff: false,
    screen: null,
  };

  function callSend(msg) {
    if (CALL.ws && CALL.ws.readyState === 1) CALL.ws.send(JSON.stringify(msg));
  }

  function connectCalls() {
    if (CALL.ws || !S.me) return;
    const proto = location.protocol === "https:" ? "wss://" : "ws://"; // nosemgrep -- follows the scheme the page was loaded with
    let ws;
    try {
      ws = new WebSocket(proto + location.host + "/api/calls/ws");
    } catch (e) {
      return;
    }
    CALL.ws = ws;
    ws.onopen = () => (CALL.delay = 1000);
    ws.onmessage = (ev) => {
      let m;
      try {
        m = JSON.parse(ev.data);
      } catch (e) {
        return;
      }
      onCallMessage(m);
    };
    ws.onclose = () => {
      CALL.ws = null;
      if (!S.me) return;
      setTimeout(connectCalls, CALL.delay);
      CALL.delay = Math.min(CALL.delay * 2, RECONNECT_MAX_MS);
    };
  }

  function stopCalls() {
    endCall();
    if (CALL.ws) {
      const ws = CALL.ws;
      CALL.ws = null;
      ws.onclose = null;
      ws.close();
    }
  }

  function ringTone(on) {
    if (CALL.tone) {
      clearInterval(CALL.tone.timer);
      try {
        CALL.tone.ctx.close();
      } catch (e) {
        // The ring tone may already be closed.
      }
      CALL.tone = null;
    }
    if (!on) return;
    try {
      const ctx = new (window.AudioContext || window.webkitAudioContext)();
      const beep = () => {
        const o = ctx.createOscillator();
        const g = ctx.createGain();
        o.frequency.value = 660;
        g.gain.value = 0.08;
        o.connect(g).connect(ctx.destination);
        o.start();
        o.stop(ctx.currentTime + CALL_BEEP_SECONDS);
      };
      beep();
      CALL.tone = { ctx, timer: setInterval(beep, CALL_BEEP_EVERY_MS) };
    } catch (e) {
      // The ring tone is optional, so the call still shows when audio is unavailable.
    }
  }

  function onCallMessage(m) {
    switch (m.t) {
      case "hello":
        CALL.id = m.id;
        CALL.ice = m.ice || [];
        break;
      case "presence":
        CALL.online = m.users || [];
        if (location.hash.startsWith("#/calls")) renderCallList();
        break;
      case "ring":
        if (CALL.room) {
          callSend({ t: "decline", room: m.room });
          return;
        }
        incomingCall(m);
        break;
      case "peers":
        for (const p of m.peers || []) startPeer(p.id, p.user, true);
        break;
      case "joined":
        startPeer(m.peer, m.user, false);
        break;
      case "signal":
        onSignal(m.from, m.user, m.data);
        break;
      case "left":
        dropPeer(m.peer);
        break;
      case "declined":
        toast(m.user + " declined the call");
        break;
      case "error":
        toast(m.error);
        if (!CALL.peers.size) endCall();
        break;
    }
  }

  function incomingCall(m) {
    if (CALL.ringing) CALL.ringing.close();
    ringTone(true);
    const back = h("div", { class: "modal-back" });
    const close = () => {
      ringTone(false);
      back.remove();
      clearTimeout(timer);
      CALL.ringing = null;
    };
    const timer = setTimeout(() => {
      callSend({ t: "decline", room: m.room });
      close();
    }, CALL_RING_MS);
    back.append(
      h(
        "div",
        { class: "modal call-ring", role: "dialog", "aria-modal": "true" },
        h("h2", null, (m.video ? "Video call from " : "Voice call from ") + m.from),
        h("p", { class: "muted" }, "Answer to join with your " + (m.video ? "camera and microphone." : "microphone.")),
        h(
          "div",
          { class: "buttons" },
          btn(
            "Decline",
            () => {
              callSend({ t: "decline", room: m.room });
              close();
            },
            "",
            "close",
          ),
          btn(
            "Answer",
            () => {
              close();
              joinCall(m.room, !!m.video);
            },
            "primary",
            "phone",
          ),
        ),
      ),
    );
    document.body.append(back);
    CALL.ringing = { close };
  }

  async function getMedia(video) {
    try {
      return await navigator.mediaDevices.getUserMedia({
        audio: true,
        video: video ? { width: { ideal: 1280 }, height: { ideal: 720 } } : false,
      });
    } catch (e) {
      if (video) {
        toast("Camera unavailable; joining with the microphone only.");
        return await navigator.mediaDevices.getUserMedia({ audio: true, video: false });
      }
      throw e;
    }
  }

  async function startCall(users, video) {
    if (!users.length) return;
    if (!window.isSecureContext) {
      toast("Calls need the HTTPS dashboard (port 8446) so the browser allows the camera and microphone.");
      return;
    }
    const b = new Uint8Array(CALL_ID_BYTES);
    crypto.getRandomValues(b);
    const room = Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
    await joinCall(room, video, { t: "ring", room, to: users, video });
  }

  /** Joins a call, where whoever starts it rings only once their own microphone is ready, so an attempt that is dropped before disturbs nobody. */
  async function joinCall(room, video, ring) {
    if (CALL.room) endCall();
    if (!window.isSecureContext) {
      toast("Calls need the HTTPS dashboard (port 8446) so the browser allows the camera and microphone.");
      callSend({ t: "decline", room });
      return;
    }
    const attempt = ++CALL.attempt;
    let media;
    try {
      media = await getMedia(video);
    } catch (e) {
      toast("Microphone unavailable: " + e.message);
      callSend({ t: "decline", room });
      return;
    }
    if (attempt !== CALL.attempt) {
      stopTracks(media);
      callSend({ t: "decline", room });
      return;
    }
    CALL.local = media;
    CALL.room = room;
    CALL.video = video;
    CALL.micOff = false;
    CALL.camOff = false;
    showCallOverlay();
    if (ring) callSend(ring);
    callSend({ t: "join", room });
  }

  function stopTracks(media) {
    for (const track of media.getTracks()) track.stop();
  }

  function endCall() {
    CALL.attempt++;
    if (!CALL.room && !CALL.local) return;
    callSend({ t: "leave" });
    for (const id of [...CALL.peers.keys()]) dropPeer(id);
    for (const media of [CALL.local, CALL.screen]) if (media) stopTracks(media);
    CALL.local = null;
    CALL.screen = null;
    CALL.room = "";
    if (CALL.overlay) CALL.overlay.remove();
    CALL.overlay = null;
  }

  function startPeer(id, user, offer) {
    if (CALL.peers.has(id) || !CALL.local) return;
    const pc = new RTCPeerConnection({ iceServers: CALL.ice });
    const tile = callTile(user, false);
    const peer = { pc, user, tile, polite: CALL.id > id, making: false, ignore: false };
    CALL.peers.set(id, peer);
    for (const t of CALL.local.getTracks()) pc.addTrack(t, CALL.local);
    if (CALL.screen) {
      const sender = pc.getSenders().find((s) => s.track && s.track.kind === "video");
      if (sender) sender.replaceTrack(CALL.screen.getVideoTracks()[0]);
    }
    pc.ontrack = (ev) => {
      tile.video.srcObject = ev.streams[0];
    };
    pc.onicecandidate = (ev) => {
      if (ev.candidate) callSend({ t: "signal", to: id, data: { candidate: ev.candidate } });
    };
    pc.onconnectionstatechange = () => {
      tile.el.classList.toggle("weak", pc.connectionState === "disconnected" || pc.connectionState === "failed");
      if (pc.connectionState === "failed") pc.restartIce();
    };
    pc.onnegotiationneeded = async () => {
      if (!offer && !peer.started) return;
      try {
        peer.making = true;
        await pc.setLocalDescription();
        callSend({ t: "signal", to: id, data: { description: pc.localDescription } });
      } catch (e) {
        console.warn("could not renegotiate the call", e);
      } finally {
        peer.making = false;
      }
    };
    peer.started = offer;
  }

  async function onSignal(from, user, data) {
    if (!CALL.peers.has(from)) startPeer(from, user, false);
    const peer = CALL.peers.get(from);
    if (!peer) return;
    const pc = peer.pc;
    peer.started = true;
    try {
      if (data.description) {
        const collision = data.description.type === "offer" && (peer.making || pc.signalingState !== "stable");
        peer.ignore = !peer.polite && collision;
        if (peer.ignore) return;
        await pc.setRemoteDescription(data.description);
        if (data.description.type === "offer") {
          await pc.setLocalDescription();
          callSend({ t: "signal", to: from, data: { description: pc.localDescription } });
        }
      } else if (data.candidate) {
        try {
          await pc.addIceCandidate(data.candidate);
        } catch (e) {
          if (!peer.ignore) throw e;
        }
      }
    } catch (e) {
      console.warn("could not apply a call signal", e);
    }
  }

  function dropPeer(id) {
    const peer = CALL.peers.get(id);
    if (!peer) return;
    peer.pc.close();
    peer.tile.el.remove();
    CALL.peers.delete(id);
    layoutTiles();
  }

  function callTile(name, local) {
    const video = h("video", { autoplay: true, playsinline: true });
    video.muted = local;
    const el = h("div", { class: "call-tile" + (local ? " me" : "") }, video, h("span", { class: "who" }, name));
    if (CALL.grid) CALL.grid.append(el);
    layoutTiles();
    return { el, video };
  }

  function layoutTiles() {
    if (!CALL.grid) return;
    const n = CALL.grid.children.length;
    let columns = 3;
    if (n <= 1) columns = 1;
    else if (n <= 4) columns = 2;
    CALL.grid.style.gridTemplateColumns = "repeat(" + columns + ", minmax(0, 1fr))";
  }

  function showCallOverlay() {
    if (CALL.overlay) CALL.overlay.remove();
    CALL.grid = h("div", { class: "call-grid" });
    const me = callTile("You", true);
    me.video.srcObject = CALL.local;
    const mic = btn(
      "Mute",
      () => {
        CALL.micOff = !CALL.micOff;
        for (const t of CALL.local.getAudioTracks()) t.enabled = !CALL.micOff;
        mic.classList.toggle("on", CALL.micOff);
        mic.querySelector(".bl").textContent = CALL.micOff ? "Unmute" : "Mute";
      },
      "",
      "mic",
    );
    const cam = btn(
      "Camera off",
      () => {
        CALL.camOff = !CALL.camOff;
        for (const t of CALL.local.getVideoTracks()) t.enabled = !CALL.camOff;
        cam.classList.toggle("on", CALL.camOff);
        cam.querySelector(".bl").textContent = CALL.camOff ? "Camera on" : "Camera off";
      },
      "",
      "video",
    );
    const share = btn(
      "Share screen",
      async () => {
        if (CALL.screen) return stopShare();
        try {
          CALL.screen = await navigator.mediaDevices.getDisplayMedia({ video: true });
        } catch (e) {
          return;
        }
        const track = CALL.screen.getVideoTracks()[0];
        track.onended = stopShare;
        for (const p of CALL.peers.values()) {
          const sender = p.pc.getSenders().find((s) => s.track && s.track.kind === "video");
          if (sender) sender.replaceTrack(track);
          else p.pc.addTrack(track, CALL.screen);
        }
        me.video.srcObject = CALL.screen;
        share.classList.add("on");
      },
      "",
      "screen",
    );
    const stopShare = () => {
      if (!CALL.screen) return;
      for (const t of CALL.screen.getTracks()) t.stop();
      CALL.screen = null;
      const cameraTrack = CALL.local && CALL.local.getVideoTracks()[0];
      for (const p of CALL.peers.values()) {
        const sender = p.pc.getSenders().find((s) => s.track && s.track.kind === "video");
        if (sender) sender.replaceTrack(cameraTrack || null);
      }
      me.video.srcObject = CALL.local;
      share.classList.remove("on");
    };
    const add = btn(
      "Add people",
      () => {
        const pick = h("div", { class: "pick" });
        const others = CALL.online.filter((u) => ![...CALL.peers.values()].some((p) => p.user === u));
        if (!others.length) pick.append(h("p", { class: "muted" }, "No one else is online."));
        for (const u of others)
          pick.append(h("label", { class: "check" }, h("input", { type: "checkbox", value: u }), " ", u));
        modal("Add people", pick, [
          { label: "Cancel" },
          {
            label: "Ring",
            primary: true,
            run: () => {
              const to = [...pick.querySelectorAll("input:checked")].map((x) => x.value);
              if (to.length) callSend({ t: "ring", room: CALL.room, to, video: CALL.video });
            },
          },
        ]);
      },
      "",
      "plus",
    );
    const hang = btn("Hang up", endCall, "danger", "hangup");
    if (!CALL.local.getVideoTracks().length) cam.disabled = true;
    CALL.overlay = h(
      "div",
      { class: "call-overlay", role: "dialog", "aria-label": "Call" },
      CALL.grid,
      h("div", { class: "call-bar" }, mic, cam, share, add, hang),
    );
    document.body.append(CALL.overlay);
    layoutTiles();
  }

  function renderCallList() {
    const box = document.getElementById("call_list");
    if (!box) return;
    clear(box);
    if (!CALL.online.length) {
      box.append(
        h(
          "p",
          { class: "muted" },
          "No one you can call is signed in to the dashboard right now. People appear here while they have the dashboard open.",
        ),
      );
      return;
    }
    const rows = CALL.online.map((u) =>
      h(
        "div",
        { class: "call-row" },
        h("label", { class: "check" }, h("input", { type: "checkbox", value: u }), " ", h("b", null, u)),
        h("span", { class: "spacer" }),
        btn("Voice", () => startCall([u], false), "small", "phone"),
        btn("Video", () => startCall([u], true), "small primary", "video"),
      ),
    );
    box.append(...rows);
  }

  async function pageCalls(main) {
    pageHead(
      main,
      "Calls",
      "Encrypted voice and video calls with anyone signed in to this dashboard, on computers and phones. Calls go directly between devices, or through this server when networks block that.",
      btn(
        "Group call",
        () => {
          const to = [...document.querySelectorAll("#call_list input:checked")].map((x) => x.value);
          if (!to.length) return toast("Tick the people to call first.");
          startCall(to, true);
        },
        "primary",
        "video",
      ),
    );
    if (!window.isSecureContext)
      main.append(
        h(
          "p",
          { class: "bad" },
          "Open the dashboard over HTTPS (port 8446) to make calls. Browsers only allow the camera and microphone on secure pages.",
        ),
      );
    main.append(panel("Online now", null, h("div", { id: "call_list", class: "call-list" })));
    connectCalls();
    renderCallList();
  }

  // A group's bar value says how the top bar shows it: tabs for each page, a menu, or nothing.
  const PAGES = [
    { group: "Operations", bar: "tabs" },
    {
      id: "map",
      title: "Map",
      icon: "map",
      barIcon: "nav-map",
      render: pageMap,
      keys: "markers positions tracks contacts home",
    },
    {
      id: "overview",
      title: "Overview",
      icon: "overview",
      barIcon: "nav-overview",
      render: pageOverview,
      keys: "home status dashboard",
    },
    { id: "chat", title: "Chat", icon: "chat", barIcon: "nav-chat", render: pageChat, keys: "messages" },
    {
      id: "calls",
      title: "Calls",
      icon: "phone",
      barIcon: "nav-calls",
      render: pageCalls,
      keys: "video call voice phone conference meeting webrtc",
    },
    { group: "Devices", barIcon: "nav-devices" },
    {
      id: "connect",
      title: "Connect a device",
      icon: "connect",
      render: pageConnect,
      keys: "qr code enroll package atak itak wintak",
    },
    {
      id: "clients",
      title: "Online now",
      icon: "online",
      render: pageClients,
      count: true,
      keys: "connected clients disconnect",
    },
    {
      id: "devices",
      title: "All devices",
      icon: "devices",
      render: pageDevices,
      keys: "history forget kml export tracks",
    },
    {
      id: "device-logs",
      title: "Device logs",
      icon: "logs",
      admin: true,
      render: pageDeviceLogs,
      keys: "client logs atak error reports support",
    },
    { group: "Shared data", barIcon: "nav-shared" },
    { id: "files", title: "Files", icon: "files", render: pageFiles, keys: "data packages upload" },
    { id: "missions", title: "Missions", icon: "missions", render: pageMissions, keys: "data sync" },
    {
      id: "video",
      title: "Video",
      icon: "video",
      render: pageVideo,
      keys: "rtsp camera live streams hls drone uas feeds",
    },
    {
      id: "feeds",
      title: "Feeds and layers",
      icon: "layers",
      admin: true,
      render: pageFeeds,
      keys: "data feeds sensors inputs map layers tiles wms",
    },
    { group: "Administration", barIcon: "nav-admin", admin: true },
    {
      id: "performance",
      title: "Performance",
      icon: "pulse",
      admin: true,
      render: pagePerformance,
      keys: "cpu memory ram disk load health resources",
    },
    {
      id: "users",
      title: "Users",
      icon: "users",
      admin: true,
      render: pageUsers,
      keys: "accounts passwords certificates",
    },
    { id: "groups", title: "Groups", icon: "groups", admin: true, render: pageGroups, keys: "channels teams" },
    {
      id: "links",
      title: "Server links",
      icon: "links",
      admin: true,
      render: pageLinks,
      keys: "federation peers tak server opentakserver freetakserver",
    },
    {
      id: "plugins",
      title: "Plugins and profiles",
      icon: "plugins",
      admin: true,
      render: pagePlugins,
      keys: "apk update server preferences",
    },
    { id: "settings", title: "Settings", icon: "settings", admin: true, render: pageSettings, keys: "configuration" },
    { id: "logs", title: "Logs", icon: "logs", admin: true, render: pageLogs, keys: "errors" },
    { group: "Account", bar: "none" },
    { id: "tokens", title: "API tokens", icon: "tokens", render: pageTokens, keys: "bearer scripts" },
    {
      id: "account",
      title: "My account",
      icon: "account",
      render: pageAccount,
      keys: "password theme dark light sign out",
    },
    { id: "plugin", title: "Plugin", icon: "plugins", hidden: true, render: pagePluginView },
  ];

  let alertEl = null;
  let countTimer = null;
  let liveEl = null;
  let pageTitleEl = null;
  let OPS = null;

  const TEAM_COLORS = {
    white: "#f2f2f2",
    yellow: "#f2d64b",
    orange: "#f08a24",
    magenta: "#e04fd9",
    red: "#e5484d",
    maroon: "#9b2c2c",
    purple: "#8e4ec6",
    "dark blue": "#3e63dd",
    blue: "#2f7ff0",
    cyan: "#3ac4d6",
    teal: "#12a594",
    green: "#46a758",
    "dark green": "#2f7a3e",
    brown: "#a0714f",
  };

  function teamColor(team) {
    return (
      TEAM_COLORS[
        String(team || "")
          .trim()
          .toLowerCase()
      ] || "var(--text-3)"
    );
  }

  function stored(key, fallback) {
    try {
      const v = localStorage.getItem("golangtakserver-" + key);
      return v === null ? fallback : v;
    } catch (e) {
      return fallback;
    }
  }

  // Saves a setting; when the browser blocks storage the choice lasts only until the page reloads.
  function store(key, value) {
    try {
      localStorage.setItem("golangtakserver-" + key, value);
    } catch (e) {
      if (!storageWarned)
        console.warn("This browser blocks saved settings, so choices last until the page reloads.", e);
      storageWarned = true;
    }
  }

  // Moves focus between a menu's items with the arrow, Home and End keys.
  function moveMenuFocus(box, ev) {
    const items = [...box.querySelectorAll(".menu-list a, .menu-list button")];
    const current = items.indexOf(document.activeElement);
    if (current < 0) return;
    let next = -1;
    if (ev.key === "ArrowDown") next = (current + 1) % items.length;
    else if (ev.key === "ArrowUp") next = (current - 1 + items.length) % items.length;
    else if (ev.key === "Home") next = 0;
    else if (ev.key === "End") next = items.length - 1;
    if (next < 0) return;
    ev.preventDefault();
    items[next].focus();
  }

  // Opens a flyout under a trigger, kept inside the bounds element, or a tool panel down the right of the map.
  function popover(trigger, build, align, bounds) {
    let box = null;
    const panel = align === "tool-panel" && bounds;
    const host = () => (panel ? bounds.parentElement : trigger.parentNode);
    const close = () => {
      if (!box) return;
      box.remove();
      box = null;
      if (panel) host().classList.remove("has-panel");
      trigger.setAttribute("aria-expanded", "false");
      document.removeEventListener("pointerdown", outside, true);
      document.removeEventListener("keydown", onKey, true);
      window.removeEventListener("resize", close);
      S.modals.delete(close);
    };
    const place = () => {
      if (panel) return;
      const r = box.getBoundingClientRect();
      let dx = 0;
      if (r.right > window.innerWidth - 8) dx = window.innerWidth - 8 - r.right;
      if (r.left + dx < 8) dx = 8 - r.left;
      if (dx) {
        box.style.left = box.offsetLeft + dx + "px";
        box.style.right = "auto";
      }
      let top = r.top;
      if (bounds) {
        const limit = bounds.getBoundingClientRect();
        const overflow = r.bottom - (limit.bottom - MENU_MARGIN_PX);
        const room = r.top - (limit.top + MENU_MARGIN_PX);
        const lift = Math.min(overflow, room);
        if (lift > 0) {
          box.style.top = box.offsetTop - lift + "px";
          top -= lift;
        }
      }
      box.style.maxHeight = Math.max(MIN_MENU_HEIGHT_PX, window.innerHeight - top - MENU_MARGIN_PX) + "px";
    };
    const outside = (ev) => {
      if (box && !box.contains(ev.target) && !trigger.contains(ev.target)) close();
    };
    const onKey = (ev) => {
      if (ev.key === "Escape") {
        ev.preventDefault();
        close();
        trigger.focus();
        return;
      }
      if (box && box.contains(document.activeElement)) moveMenuFocus(box, ev);
    };
    trigger.setAttribute("aria-haspopup", "true");
    trigger.setAttribute("aria-expanded", "false");
    const open = (focusFirstItem) => {
      if (box) return;
      box = h(
        "div",
        { class: "pop " + (align || "left"), onclick: (ev) => ev.target.closest("a,[data-close]") && close() },
        build(close),
      );
      host().append(box);
      if (panel) host().classList.add("has-panel");
      place();
      trigger.setAttribute("aria-expanded", "true");
      document.addEventListener("pointerdown", outside, true);
      document.addEventListener("keydown", onKey, true);
      if (!panel) window.addEventListener("resize", close);
      S.modals.add(close);
      const first = (box.querySelector(".panel-body") || box).querySelector("a,button,input,select");
      if (first && focusFirstItem) first.focus();
    };
    trigger.addEventListener("click", () => (box ? close() : open(true)));
    return { open: open, close: close, isOpen: () => box !== null };
  }

  function mark(size) {
    const ns = "http://www.w3.org/2000/svg";
    const svg = document.createElementNS(ns, "svg");
    const s = String(size || ICON_SIZE_PX.default);
    svg.setAttribute("width", s);
    svg.setAttribute("height", s);
    svg.setAttribute("viewBox", "0 0 32 32");
    svg.setAttribute("aria-hidden", "true");
    svg.setAttribute("class", "mark");
    const bg = document.createElementNS(ns, "rect");
    bg.setAttribute("width", "32");
    bg.setAttribute("height", "32");
    bg.setAttribute("fill", "currentColor");
    const g = document.createElementNS(ns, "path");
    g.setAttribute("d", "M10 10h12v12H10z M16 4v6 M16 22v6 M4 16h6 M22 16h6");
    g.setAttribute("fill", "none");
    g.style.stroke = "var(--canvas)";
    g.setAttribute("stroke-width", "2.4");
    svg.append(bg, g);
    return svg;
  }

  function setLive(on) {
    if (!liveEl) return;
    liveEl.classList.toggle("off", !on);
    liveEl.title = TR(
      on ? "Receiving live updates from the server" : "Live updates paused. Reconnecting to the server.",
    );
    clear(liveEl).append(
      h("span", { class: "dot", "aria-hidden": "true" }),
      h("span", { class: "lt" }, on ? "Live" : "Reconnecting"),
    );
  }

  function updateAlert() {
    if (!alertEl) return;
    const list = emergencies();
    alertEl.style.display = list.length ? "" : "none";
    if (!list.length) return;
    const first = list[0];
    alertEl.onclick = () => {
      if (OPS) setTimeout(() => OPS.focusAlert(first), 0);
    };
    const sender = S.events.get(alertSender(first));
    const text =
      list.length === 1
        ? ["Emergency: ", (sender && sender.callsign) || first.callsign || first.uid, ", ", alertName(first.type)]
        : [list.length + " active emergencies"];
    clear(alertEl).append(icon("alert", 18), h("span", null, ...text), h("span", { class: "go" }, "View on map"));
  }

  function isDevice(c) {
    return !c.internal && c.kind !== "peer" && c.kind !== "federation";
  }

  async function updateCount() {
    const countEls = document.querySelectorAll(".online-count");
    if (!countEls.length || !S.me) return;
    try {
      const list = await api("GET", "/api/clients");
      const deviceCount = String(list.filter(isDevice).length);
      for (const el of countEls) el.textContent = deviceCount;
    } catch (e) {
      // The count keeps its last value when the server cannot be reached.
    }
  }

  function openPalette() {
    if (document.querySelector(".palette")) return;
    const items = [];
    for (const p of PAGES) {
      if (!p.id || p.hidden || (p.admin && !S.me.admin)) continue;
      items.push({ title: p.title, where: "Page", icon: p.icon, hash: "#/" + p.id, keys: p.keys || "" });
    }
    if (S.me.admin)
      for (const s of SETTINGS_SECTIONS)
        items.push({
          title: s.title,
          where: "Settings",
          icon: "settings",
          hash: "#/settings/" + s.id,
          keys: s.keys || "",
        });
    const searchInput = h("input", {
      type: "text",
      placeholder: "Go to a page or setting",
      "aria-label": "Go to a page or setting",
      autocomplete: "off",
      spellcheck: "false",
    });
    const list = h("ul", { role: "listbox" });
    const back = h("div", { class: "modal-back" });
    const box = h(
      "div",
      { class: "modal palette", role: "dialog", "aria-modal": "true", "aria-label": "Go to" },
      h("div", { class: "q" }, icon("search", 18), searchInput),
      list,
      h(
        "div",
        { class: "foot" },
        h("span", null, h("kbd", null, "↑"), " ", h("kbd", null, "↓"), " to move"),
        h("span", null, h("kbd", null, "Enter"), " to open"),
        h("span", null, h("kbd", null, "Esc"), " to close"),
      ),
    );
    let shown = [];
    let at = 0;
    const close = () => {
      back.remove();
      document.removeEventListener("keydown", onKey, true);
      S.modals.delete(close);
    };
    S.modals.add(close);
    const pick = (it) => {
      close();
      if (it) location.hash = it.hash;
    };
    const draw = () => {
      const f = searchInput.value.trim().toLowerCase();
      shown = items.filter((it) => !f || (it.title + " " + it.where + " " + it.keys).toLowerCase().includes(f));
      shown.sort((a, b) => Number(!a.title.toLowerCase().startsWith(f)) - Number(!b.title.toLowerCase().startsWith(f)));
      at = Math.min(at, Math.max(0, shown.length - 1));
      clear(list);
      if (!shown.length) list.append(h("li", { class: "none" }, 'Nothing matches "' + searchInput.value.trim() + '".'));
      shown.forEach((it, i) =>
        list.append(
          h(
            "li",
            {
              class: i === at ? "on" : "",
              role: "option",
              "aria-selected": String(i === at),
              onmousemove: () => {
                if (at !== i) {
                  at = i;
                  draw();
                }
              },
              onmousedown: (ev) => (ev.preventDefault(), pick(it)),
            },
            icon(it.icon, 16),
            h("span", { class: "t" }, it.title),
            h("span", { class: "where" }, it.where),
          ),
        ),
      );
      const on = list.querySelector(".on");
      if (on) on.scrollIntoView({ block: "nearest" });
    };
    const onKey = (ev) => {
      if (ev.key === "Escape") {
        ev.preventDefault();
        close();
      } else if (ev.key === "ArrowDown" || ev.key === "ArrowUp") {
        ev.preventDefault();
        if (shown.length) at = (at + (ev.key === "ArrowDown" ? 1 : shown.length - 1)) % shown.length;
        draw();
      } else if (ev.key === "Enter") {
        ev.preventDefault();
        pick(shown[at]);
      }
    };
    searchInput.addEventListener("input", () => {
      at = 0;
      draw();
    });
    document.addEventListener("keydown", onKey, true);
    back.addEventListener("mousedown", (ev) => {
      if (ev.target === back) close();
    });
    back.append(box);
    document.body.append(back);
    draw();
    searchInput.focus();
  }

  document.addEventListener("keydown", (ev) => {
    if (!S.me || !document.getElementById("main")) return;
    const typing = ev.target.closest && ev.target.closest("input,textarea,select,[contenteditable]");
    if (
      (ev.key === "k" && (ev.ctrlKey || ev.metaKey)) ||
      (ev.key === "/" && !typing && !ev.ctrlKey && !ev.metaKey && !ev.altKey)
    ) {
      ev.preventDefault();
      openPalette();
    }
  });

  function navGroups() {
    const groups = [];
    let cur = null;
    for (const p of PAGES) {
      if (p.group) {
        cur = p.admin && !S.me.admin ? null : { title: p.group, barIcon: p.barIcon, bar: p.bar || "menu", pages: [] };
        if (cur) groups.push(cur);
        continue;
      }
      if (!cur || p.hidden || (p.admin && !S.me.admin)) continue;
      cur.pages.push(p);
    }
    return groups.filter((g) => g.pages.length);
  }

  function menuLink(href, iconName, title, isCurrent) {
    return h(
      "a",
      { href: href, role: "menuitem", "aria-current": isCurrent ? "page" : null },
      icon(iconName, 16),
      h("span", { class: "t" }, title),
    );
  }

  // A solid top bar icon, sized and colored by the .nav-ico rules.
  function topNavIcon(name) {
    const svg = icon(name, ICON_SIZE_PX.toolbar);
    svg.classList.add("nav-ico");
    return svg;
  }

  let openSectionMenu = null;

  // A top bar tab whose menu of pages opens on mouse hover or on click; pageIds lists the pages that mark it as current.
  function topNavMenu(title, iconName, pageIds, buildLinks) {
    const trigger = h(
      "button",
      { type: "button", class: "tab", "data-pages": pageIds, title: title, "aria-label": title },
      topNavIcon(iconName),
      h("span", { class: "tl" }, title),
      icon("chevron", 12),
    );
    const menu = popover(trigger, () => h("div", { class: "menu-list", role: "menu" }, buildLinks()), "left");
    const wrap = h("div", { class: "tabwrap" }, trigger);
    let openedByHover = false;
    let hoverTimer = null;
    const afterDelay = (action, delayMs) => {
      clearTimeout(hoverTimer);
      hoverTimer = setTimeout(action, delayMs);
    };
    const openByHover = () => {
      if (openSectionMenu && openSectionMenu !== menu) openSectionMenu.close();
      openedByHover = true;
      openSectionMenu = menu;
      menu.open(false);
    };
    wrap.addEventListener("pointerenter", (ev) => {
      if (ev.pointerType !== "mouse") return;
      clearTimeout(hoverTimer);
      if (menu.isOpen()) return;
      const isSwitchingMenus = Boolean(openSectionMenu && openSectionMenu !== menu && openSectionMenu.isOpen());
      afterDelay(openByHover, isSwitchingMenus ? 0 : MENU_HOVER_OPEN_MS);
    });
    wrap.addEventListener("pointerleave", (ev) => {
      if (ev.pointerType !== "mouse") return;
      if (!menu.isOpen()) clearTimeout(hoverTimer);
      else if (openedByHover) afterDelay(() => menu.close(), MENU_HOVER_CLOSE_MS);
    });
    // Clicking a menu that hover opened keeps it open; otherwise the click opens or closes it as usual.
    wrap.addEventListener(
      "click",
      (ev) => {
        if (ev.target.closest(".pop")) return;
        clearTimeout(hoverTimer);
        const keepHoverMenuOpen = openedByHover && menu.isOpen();
        openedByHover = false;
        openSectionMenu = menu;
        if (keepHoverMenuOpen) ev.stopPropagation();
      },
      true,
    );
    return wrap;
  }

  function buildTopNav() {
    const topNav = h("nav", { class: "topnav", "aria-label": "Sections" });
    for (const group of navGroups()) {
      if (group.bar === "none") continue;
      if (group.bar === "tabs") {
        for (const page of group.pages)
          topNav.append(
            h(
              "a",
              {
                class: "tab",
                href: "#/" + page.id,
                "data-pages": page.id,
                title: page.title,
                "aria-label": page.title,
              },
              topNavIcon(page.barIcon),
              h("span", { class: "tl" }, page.title),
            ),
          );
        continue;
      }
      const pageIds = group.pages.map((page) => page.id).join(" ");
      topNav.append(
        topNavMenu(group.title, group.barIcon, pageIds, () =>
          group.pages.map((page) => menuLink("#/" + page.id, page.icon, page.title, page.id === S.page)),
        ),
      );
    }
    return topNav;
  }

  function showPageTitle(title) {
    document.title = TR(title);
    if (pageTitleEl) pageTitleEl.textContent = TR(title);
  }

  function isDarkNow() {
    return getComputedStyle(document.documentElement).colorScheme === "dark";
  }

  function layout() {
    stopOps();
    clear(root);
    const side = h("aside", { class: "side", id: "side", "aria-label": "Navigation" });
    const scrim = h("div", { class: "scrim" });
    alertEl = h("a", { class: "banner", href: "#/map", style: "display:none", role: "alert" });
    liveEl = h("span", { class: "live", role: "status" });
    setLive(!!(S.ws && S.ws.readyState === 1));
    const mac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
    const topNavQuery = window.matchMedia("(min-width: " + TOP_NAV_MIN_WIDTH_PX + "px)");
    let head, work;
    const setOpen = (open) => {
      if (topNavQuery.matches) return;
      if (side.classList.contains("open") === open) return;
      side.classList.toggle("open", open);
      menuBtn.setAttribute("aria-expanded", String(open));
      for (const el of [head, work, OPS && OPS.stage, OPS && OPS.panel]) if (el) el.inert = open;
      if (open) {
        const a = side.querySelector("nav a.active") || side.querySelector("nav a");
        if (a) a.focus();
      } else menuBtn.focus();
    };
    const menuBtn = h(
      "button",
      {
        type: "button",
        class: "icon-only ghost menu",
        "aria-label": "Menu",
        title: "Menu",
        "aria-controls": "side",
        "aria-expanded": "false",
        onclick: () => setOpen(!side.classList.contains("open")),
      },
      icon("menu", 18),
    );
    scrim.addEventListener("click", () => setOpen(false));
    S.closeSide = () => setOpen(false);
    side.addEventListener("keydown", (ev) => {
      if (ev.key === "Escape") {
        ev.preventDefault();
        setOpen(false);
      }
    });
    const nav = h("nav", { "aria-label": "Sections" });
    const topNav = buildTopNav();
    for (const g of navGroups()) {
      nav.append(h("div", { class: "group" }, g.title));
      for (const p of g.pages) {
        const count = p.count ? h("span", { class: "count online-count", title: "Connected now" }) : null;
        nav.append(
          h(
            "a",
            { href: "#/" + p.id, "data-page": p.id, title: p.title, onclick: () => setOpen(false) },
            icon(p.icon),
            h("span", { class: "t" }, p.title),
            count,
          ),
        );
      }
    }
    const ribbon = h("div", { class: "ribbon" });
    // Hides button labels when the command bar would overflow with them shown.
    const fit = () => {
      ribbon.classList.remove("tight");
      const isOverflowing = ribbon.scrollWidth > ribbon.clientWidth;
      ribbon.classList.toggle("tight", isOverflowing);
    };
    api("GET", "/api/plugin-pages")
      .then((list) => {
        S.pluginPages = list;
        if (!list.length) return;
        nav.append(h("div", { class: "group" }, "Plugins"));
        for (const p of list)
          nav.append(
            h(
              "a",
              {
                href: "#/plugin/" + enc(p.name),
                "data-page": "plugin",
                "data-plugin": p.name,
                title: p.description || p.page,
                onclick: () => setOpen(false),
              },
              icon("plugins"),
              h("span", { class: "t" }, p.page),
            ),
          );
        topNav.append(
          topNavMenu("Plugins", "nav-plugins", "plugin", () =>
            list.map((p) => menuLink("#/plugin/" + enc(p.name), "plugins", p.page, false)),
          ),
        );
        markPluginNav();
        markTabs();
        fit();
      })
      .catch(() => {});
    side.append(
      h(
        "div",
        { class: "side-head" },
        h("span", { class: "srv" }, "Menu"),
        h(
          "button",
          {
            type: "button",
            class: "icon-only ghost",
            title: "Close",
            "aria-label": "Close",
            onclick: () => setOpen(false),
          },
          icon("close", 18),
        ),
      ),
      nav,
      h(
        "div",
        { class: "me" },
        h(
          "a",
          { class: "who", href: "#/account", title: "My account", onclick: () => setOpen(false) },
          icon("account", 18),
          h(
            "span",
            { style: "min-width:0" },
            h("b", null, S.me.user),
            h("small", null, S.me.admin ? "Administrator" : "User"),
          ),
        ),
        h(
          "button",
          { type: "button", class: "icon-only ghost", title: "Sign out", "aria-label": "Sign out", onclick: signOut },
          icon("signout", 18),
        ),
      ),
    );
    const findBtn = h(
      "button",
      {
        type: "button",
        class: "find",
        onclick: openPalette,
        title: TR("Go to a page or setting") + (mac ? " (⌘K)" : " (Ctrl+K)"),
        "aria-label": "Go to a page or setting",
        "aria-keyshortcuts": mac ? "Meta+K" : "Control+K",
      },
      icon("search", 16),
      h("span", { class: "ph" }, "Search pages and settings"),
      h("kbd", null, mac ? "⌘K" : "Ctrl K"),
    );
    const themeBtn = h("button", {
      type: "button",
      class: "icon-only ghost",
      title: "Switch between light and dark",
      "aria-label": "Switch between light and dark",
    });
    const paintTheme = () => clear(themeBtn).append(icon(isDarkNow() ? "sun" : "moon", ICON_SIZE_PX.toolbar));
    themeBtn.addEventListener("click", () => setTheme(isDarkNow() ? "light" : "dark"));
    const userBtn = h(
      "button",
      { type: "button", class: "user ghost", "aria-label": "Account menu", title: S.me.user },
      icon("account", 18),
      h("span", { class: "un" }, S.me.user),
      icon("chevron", 14),
    );
    popover(
      userBtn,
      () =>
        h(
          "div",
          { class: "menu-list", role: "menu" },
          h(
            "div",
            { class: "menu-head" },
            h("b", null, S.me.user),
            h("small", null, S.me.admin ? "Administrator" : "User"),
          ),
          h("a", { href: "#/account", role: "menuitem" }, icon("account", 16), h("span", { class: "t" }, "My account")),
          h("a", { href: "#/tokens", role: "menuitem" }, icon("tokens", 16), h("span", { class: "t" }, "API tokens")),
          h(
            "button",
            { type: "button", role: "menuitem", "data-close": "1", onclick: signOut },
            icon("signout", 16),
            h("span", { class: "t" }, "Sign out"),
          ),
        ),
      "right",
    );
    const dockBtn = h(
      "button",
      { type: "button", class: "ghost dock-btn", "aria-controls": "dock", title: "Contacts" },
      icon("contacts", 18),
      h("span", { class: "lbl" }, "Contacts"),
    );
    ribbon.append(
      h(
        "a",
        {
          class: "skip",
          href: "#main",
          onclick: (ev) => (ev.preventDefault(), document.getElementById("main").focus()),
        },
        "Skip to content",
      ),
      menuBtn,
      h("span", { class: "spacer" }),
      topNav,
      findBtn,
      liveEl,
      themeBtn,
      h("div", { class: "tabwrap" }, userBtn),
    );
    pageTitleEl = h("span", { class: "ctx-title" });
    const mapTools = h("div", { class: "ctx-tools" });
    const contextBar = h(
      "div",
      { class: "ctxbar" },
      pageTitleEl,
      h("span", { class: "vsep", "aria-hidden": "true" }),
      h(
        "a",
        { class: "ctx-meta", href: "#/clients", title: "Connected now" },
        h("span", null, "Online now"),
        h("b", { class: "online-count" }),
      ),
      h("span", { class: "spacer" }),
      mapTools,
      dockBtn,
    );
    const marking = (S.me.classification || "").trim();
    const level = /TOP SECRET/i.test(marking)
      ? "ts"
      : /SECRET/i.test(marking)
        ? "s"
        : /CONFIDENTIAL/i.test(marking)
          ? "c"
          : /CUI|CONTROLLED/i.test(marking)
            ? "cui"
            : "u";
    const markEl = marking ? h("div", { class: "marking " + level, role: "note" }, marking) : null;
    head = h("header", { class: "masthead" }, markEl, ribbon, contextBar, alertEl);
    const main = h("main", { id: "main", tabindex: "-1" });
    work = h("div", { class: "work" }, main);
    const app = h("div", { class: "app" }, head, side, scrim);
    topNavQuery.addEventListener("change", () => {
      side.classList.remove("open");
      menuBtn.setAttribute("aria-expanded", "false");
      for (const el of [head, work, OPS && OPS.stage, OPS && OPS.panel]) if (el) el.inert = false;
    });
    const setDock = (open) => {
      app.classList.toggle("dock-open", open);
      dockBtn.setAttribute("aria-pressed", String(open));
    };
    dockBtn.addEventListener("click", () => OPS.dock(!app.classList.contains("dock-open")));
    OPS = buildOps(setDock);
    mapTools.append(OPS.tools);
    app.append(OPS.stage, OPS.panel, work);
    root.append(app);
    const sizeHead = () => app.style.setProperty("--head-h", head.offsetHeight + "px");
    if (window.ResizeObserver) {
      new ResizeObserver(sizeHead).observe(head);
      new ResizeObserver(fit).observe(ribbon);
    } else window.addEventListener("resize", fit);
    sizeHead();
    fit();
    if (document.fonts) document.fonts.ready.then(fit);
    paintTheme();
    const onTheme = () => {
      paintTheme();
      if (OPS) OPS.restyle();
    };
    new MutationObserver(onTheme).observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-theme"],
    });
    if (window.matchMedia) window.matchMedia("(prefers-color-scheme: dark)").addEventListener("change", onTheme);
    updateAlert();
    clearInterval(countTimer);
    countTimer = setInterval(updateCount, COUNT_REFRESH_MS);
    updateCount();
  }

  function markTabs() {
    const app = document.querySelector(".app");
    if (app) app.classList.toggle("on-map", S.page === "map");
    for (const tab of document.querySelectorAll(".topnav .tab")) {
      const isCurrent = tab.dataset.pages.split(" ").includes(S.page);
      tab.classList.toggle("active", isCurrent);
      if (isCurrent && tab.tagName === "A") tab.setAttribute("aria-current", "page");
      else tab.removeAttribute("aria-current");
    }
  }

  // Google map types, keyed by the lyrs code their tile URLs use.
  const GOOGLE_MAP_TYPES = [
    { code: "s", title: "Satellite", isImagery: true },
    { code: "y", title: "Hybrid (satellite with labels)", isImagery: true },
    { code: "m", title: "Roadmap", isImagery: false },
    { code: "p", title: "Terrain", isImagery: false },
    { code: "t", title: "Terrain without labels", isImagery: false },
    { code: "r", title: "Roadmap (alternative)", isImagery: false },
    { code: "h", title: "Roads and labels only", isImagery: false },
  ];
  const GOOGLE_STYLE_PREFIX = "google:";
  const GOOGLE_SATELLITE_STYLE = GOOGLE_STYLE_PREFIX + "s";
  const GOOGLE_TILE_SUBDOMAINS = "0123";
  const STOCK_TILE_URL = "https://tile.openstreetmap.org/{z}/{x}/{y}.png";
  const OSM_STYLE = "osm";

  function googleMapType(styleId) {
    if (!styleId.startsWith(GOOGLE_STYLE_PREFIX)) return null;
    return GOOGLE_MAP_TYPES.find((mapType) => GOOGLE_STYLE_PREFIX + mapType.code === styleId) || null;
  }

  // ATAK's scale bar keeps one length and shows the exact distance it spans.
  const SCALE_BAR_PX = 136;
  // Space between the map toolbar and the panels and details box that open below it.
  const MAP_TOP_GAP_PX = 8;

  function scaleText(meters) {
    if (meters < METERS_PER_KM) return Math.round(meters) + " m";
    const km = meters / METERS_PER_KM;
    if (km < 10) return km.toFixed(2) + " km";
    if (km < 100) return km.toFixed(1) + " km";
    return Math.round(km) + " km";
  }

  // Returns where a drawing starts, from its points or, for freehand, its first stroke.
  function firstShapePoint(sh) {
    if (!sh) return null;
    if (sh.points && sh.points.length) return sh.points[0];
    if (sh.lines && sh.lines.length && sh.lines[0].length) return sh.lines[0][0];
    return null;
  }

  function googleTileUrl(mapType) {
    return "https://mt{s}.google.com/vt/lyrs=" + mapType.code + "&x={x}&y={y}&z={z}";
  }

  // Google satellite, unless the administrator pointed the server at its own tiles, as offline networks do.
  function defaultMapStyle() {
    const hasOwnTileServer = Boolean(S.me.tileUrl) && S.me.tileUrl !== STOCK_TILE_URL;
    return hasOwnTileServer ? "auto" : GOOGLE_SATELLITE_STYLE;
  }

  // ATAK's drawing and spot map colors, as names and RGB hex.
  const DRAW_COLORS = [
    ["White", "ffffff"],
    ["Yellow", "ffff00"],
    ["Orange", "ff7700"],
    ["Red", "ff0000"],
    ["Magenta", "ff00ff"],
    ["Purple", "800080"],
    ["Blue", "0000ff"],
    ["Cyan", "00ffff"],
    ["Green", "00ff00"],
    ["Brown", "a0714f"],
    ["Black", "000000"],
  ];
  const DEFAULT_DRAW_COLOR = "ff0000";
  const DEFAULT_ROUTE_COLOR = "ffffff";
  const OPAQUE_PERCENT = 100;
  const CHANNEL_MAX = 255;
  // Fill opacity choices in percent, where ATAK fills new shapes at about 60.
  const FILL_PERCENTS = [0, 20, 40, 60, 80, 100];
  const DEFAULT_FILL_PERCENT = 60;
  const LINE_WEIGHTS = [1, 2, 3, 4, 5, 6, 8, 10];
  const DEFAULT_LINE_WEIGHT = 3;
  const KEEP_CHOICES = [
    ["60", "1 hour"],
    ["1440", "1 day"],
    ["10080", "7 days"],
    ["43200", "30 days"],
  ];
  const DEFAULT_KEEP_MINUTES = "1440";
  // The zoom the map moves to for a typed position, unless it is already closer.
  const GO_TO_ZOOM = 16;
  const SWATCH_PX = 26;
  const OPAQUE_WHITE_ARGB = "-1";

  // Turns RGB hex and an opacity in percent into the signed ARGB number TAK clients write.
  function argbOf(hex, percent) {
    const alpha = Math.round((percent * CHANNEL_MAX) / OPAQUE_PERCENT);
    return (alpha << 24) | parseInt(hex, 16) | 0;
  }

  function cssOf(hex, percent) {
    const n = parseInt(hex, 16);
    const channels = [(n >> 16) & CHANNEL_MAX, (n >> 8) & CHANNEL_MAX, n & CHANNEL_MAX];
    return "rgba(" + channels.join(",") + "," + percent / OPAQUE_PERCENT + ")";
  }

  // Reads a drawing's CSS color back into RGB hex and an opacity in percent.
  function colorParts(css) {
    const m = /rgba?\((\d+),\s*(\d+),\s*(\d+)(?:,\s*([\d.]+))?\)/.exec(css || "");
    if (!m) return null;
    const hex = [m[1], m[2], m[3]].map((c) => Number(c).toString(16).padStart(2, "0")).join("");
    const alpha = m[4] === undefined ? 1 : Number(m[4]);
    return { hex: hex, percent: Math.round(alpha * OPAQUE_PERCENT) };
  }

  function nearestFillPercent(percent) {
    return FILL_PERCENTS.reduce((best, p) => (Math.abs(p - percent) < Math.abs(best - percent) ? p : best));
  }

  // Each drawing tool's menu name, the name ATAK numbers new ones with, and what to tap.
  const DRAW_KINDS = {
    rectangle: { title: "Rectangle", name: "Rectangle", help: "Select two opposite corners", filled: true },
    polygon: { title: "Polygon", name: "Shape", help: "Select each corner, then choose Finish", filled: true },
    line: { title: "Line", name: "Shape", help: "Select each point, then choose Finish" },
    freehand: { title: "Freehand", name: "Freehand", help: "Drag on the map to draw, then choose Finish" },
    circle: {
      title: "Circle",
      name: "Drawing Circle",
      help: "Select the center, then a point on the edge",
      filled: true,
      labels: true,
    },
    ellipse: {
      title: "Ellipse",
      name: "Ellipse",
      help: "Select the center, the end of the long axis, then the width",
      filled: true,
    },
    "range-bearing": { title: "Range and bearing line", name: "R&B", help: "Select the start, then the end" },
    "range-ring": {
      title: "Range ring",
      name: "R&B Circle",
      help: "Select the center, then a point on the ring",
      labels: true,
    },
    route: { title: "Route", name: "Route", help: "Select each waypoint in order, then choose Finish" },
    // ATAK's BP/HA is always its purple with a light fill, placed from the Mission palette.
    bpha: { title: "BP/HA", name: "BP HA", help: "", filled: true, fillPercent: 15, color: "7f007f" },
  };
  const SHAPE_TOOLS = ["rectangle", "polygon", "line", "freehand", "circle", "ellipse"];
  const RANGE_TOOLS = ["range-bearing", "range-ring"];
  const LINE_STYLES = [
    ["solid", "Solid"],
    ["dashed", "Dashed"],
    ["dotted", "Dotted"],
  ];
  // ATAK's north reference and range unit codes, and the names the map's readout uses for them.
  const NORTH_REFS = [
    ["0", "True north"],
    ["1", "Magnetic north"],
    ["2", "Grid north"],
  ];
  const RANGE_UNITS = [
    ["1", "Metric"],
    ["0", "Imperial"],
    ["2", "Nautical"],
  ];
  const NORTH_REF_CODES = { true: "0", magnetic: "1", grid: "2" };
  const RANGE_UNIT_CODES = { english: "0", metric: "1", nautical: "2" };
  const ROUTE_METHODS = ["Driving", "Walking", "Flying", "Swimming", "Watercraft"];
  // ATAK draws range and bearing lines against magnetic north in meters unless told otherwise.
  const DEFAULT_NORTH_REF = "1";
  const DEFAULT_RANGE_UNITS = "1";

  // ATAK's marker subtypes, each the part of the CoT type after the affiliation letter.
  const MARKER_SUBTYPES = [
    ["G", "Ground"],
    ["G-U-C-D", "Air Defense"],
    ["G-E-W-A", "Anti-Aircraft Artillery"],
    ["A", "Aircraft"],
    ["G-U-C-F", "Artillery"],
    ["G-I", "Building"],
    ["G-E-X-M", "Mine"],
    ["S", "Ship"],
    ["G-U-C-I-d", "Sniper"],
    ["G-U-C-D-M", "Surface to Air Missile"],
    ["G-E-V-A-T", "Tank"],
    ["G-U-C-I", "Troops"],
    ["G-E-V", "Vehicles"],
  ];
  const DEFAULT_MARKER_SUBTYPE = "G";
  // The affiliations in the order ATAK shows them, with the letter ATAK starts a dropped marker's name with.
  const AFFILIATIONS = [
    { code: "u", title: "Unknown", letter: "U" },
    { code: "n", title: "Neutral", letter: "N" },
    { code: "h", title: "Hostile", letter: "R" },
    { code: "f", title: "Friendly", letter: "F" },
  ];
  const MISSION_POINTS = [
    ["b-m-p-c-cp", "Control point"],
    ["b-m-p-c-ip", "Initial point"],
    ["bpha", "BP/HA"],
    ["b-m-p-w-GOTO", "Waypoint"],
    ["b-m-p-s-p-loc", "Sensor"],
    ["b-m-p-s-p-op", "Observation post"],
  ];
  // The palettes ATAK's point dropper lists before its icon sets.
  const PALETTES = [
    ["markers", "Markers"],
    ["mission", "Mission"],
    ["spot", "Spot Map"],
    ["vehicles", "Vehicle Models"],
    ["reference", "Reference Point"],
  ];
  const DEFAULT_PALETTE = "markers";
  const ICONSET_PALETTE = "set:";
  const SPOT_TYPE = "b-m-p-s-m";
  const VEHICLE_SWATCH_PX = 56;
  const DEFAULT_VEHICLE_COLOR = "ffffff";
  const DEFAULT_VEHICLE_GROUP = "Aircraft";
  const DEFAULT_REFERENCE_BACKGROUND = "0000ff";
  const DEFAULT_REFERENCE_TEXT = "ffffff";

  // The next free number after a name ATAK counts up, such as Shape 3 after Shape 2, or 4 after 3 with no prefix.
  function nextNumberedName(prefix) {
    const lead = prefix ? prefix + " " : "";
    let most = 0;
    for (const v of S.events.values()) {
      const name = v.callsign || "";
      if (!name.startsWith(lead)) continue;
      const n = Number(name.slice(lead.length));
      if (name.length > lead.length && Number.isInteger(n)) most = Math.max(most, n);
    }
    return lead + (most + 1);
  }

  // ATAK names a dropped point by a lead, the day and the time, such as BADER.27.223010 or R.21.175526.
  function timeStampedName(lead) {
    const now = new Date();
    const two = (n) => String(n).padStart(2, "0");
    const clock = two(now.getHours()) + two(now.getMinutes()) + two(now.getSeconds());
    return lead + "." + two(now.getDate()) + "." + clock;
  }

  // Draws a point the way the map draws it, for the point dropper's buttons.
  function pointSwatch(v) {
    const ratio = window.devicePixelRatio || 1;
    const size = Math.round(SWATCH_PX * ratio);
    const c = h("canvas", { width: size, height: size, class: "point-swatch", "aria-hidden": "true" });
    const ctx = c.getContext("2d");
    ctx.scale(ratio, ratio);
    const mid = SWATCH_PX / 2;
    if (v.model) {
      Vehicles.swatch(ctx, v.model.name, SWATCH_PX);
      return c;
    }
    const style = TakPoints.styleOf(v, {});
    if (style) TakPoints.draw(ctx, style, { v: v, label: "" }, mid, mid, null);
    else MilSym.draw(ctx, v.type, mid, mid, MilSym.fitSize(v.type, SWATCH_PX - 4), "#000");
    return c;
  }

  function choiceButton(picture, title, onclick) {
    return h(
      "button",
      { type: "button", class: "point-choice", title: title, "data-close": "", onclick: onclick },
      picture,
      h("span", null, title),
    );
  }

  function colorChoice(name, selectedHex) {
    const known = DRAW_COLORS.some(([, hex]) => hex === selectedHex);
    const colors = known ? DRAW_COLORS : [["Current color", selectedHex], ...DRAW_COLORS];
    return h(
      "div",
      { class: "color-choice", role: "radiogroup", "aria-label": "Color" },
      colors.map(([title, hex]) =>
        h(
          "label",
          { class: "color-swatch", title: title },
          h("input", { type: "radio", name: name, value: hex, checked: hex === selectedHex, "aria-label": title }),
          h("i", { style: "background:#" + hex }),
        ),
      ),
    );
  }

  // Returns where a drawing's points are, in the form the drawing endpoint takes them, for editing.
  function drawingGeometry(v) {
    const sh = v.shape;
    if (sh.kind === "freehand") return { lines: sh.lines };
    if (sh.radius) return { points: [[v.lat, v.lon]], radius: sh.radius, minor: sh.minor, angle: sh.angle };
    if (sh.kind === "route") return { points: sh.points, names: sh.names };
    return { points: sh.points };
  }

  function sketchReadout(measure) {
    if (measure.range) return fmtDist(measure.range);
    if (measure.minor) return fmtDist(measure.radius * 2) + " × " + fmtDist(measure.minor * 2);
    if (measure.radius) return TR("Radius") + " " + fmtDist(measure.radius);
    if (measure.length) return fmtDist(measure.length);
    return "";
  }

  // The color a new drawing starts with: its kind's own color, white for a route, or the last one used.
  function startColor(kind) {
    const meta = DRAW_KINDS[kind];
    if (meta.color) return meta.color;
    if (kind === "route") return DEFAULT_ROUTE_COLOR;
    return stored("draw-color", DEFAULT_DRAW_COLOR);
  }

  // The rows of the form that names and styles a drawing, starting from an existing drawing when editing.
  function drawingFormRows(kind, existing, startName) {
    const meta = DRAW_KINDS[kind];
    const sh = existing ? existing.shape : null;
    const stroke = (sh && colorParts(sh.stroke)) || { hex: startColor(kind) };
    const name = existing ? existing.callsign : startName || nextNumberedName(meta.name);
    const weight = String((sh && Math.round(sh.width)) || DEFAULT_LINE_WEIGHT);
    const rows = [
      field("Name", input("dname", name, { required: true })),
      field("Color", colorChoice("dcolor", stroke.hex)),
      field(
        "Line weight",
        select(
          "dweight",
          LINE_WEIGHTS.map((w) => [String(w), String(w)]),
          weight,
        ),
      ),
      field("Line style", select("dstyle", LINE_STYLES, (sh && sh.dash) || "solid")),
    ];
    if (meta.filled && !meta.fillPercent) {
      const fill = sh && colorParts(sh.fill);
      const percent = fill ? nearestFillPercent(fill.percent) : DEFAULT_FILL_PERCENT;
      const choices = FILL_PERCENTS.map((p) => [String(p), p + "%"]);
      choices[0] = ["0", "None"];
      rows.push(field("Fill", select("dfill", choices, String(percent))));
    }
    if (meta.labels) {
      const labelsOn = sh ? sh.labels : true;
      rows.push(field("Labels", checkbox("dlabels", labelsOn, "Show the radius")));
    }
    if (kind === "range-bearing") {
      const north = sh ? NORTH_REF_CODES[sh.northRef] || "0" : DEFAULT_NORTH_REF;
      const units = sh ? RANGE_UNIT_CODES[sh.units] || "1" : DEFAULT_RANGE_UNITS;
      rows.push(
        field("North", select("dnorth", NORTH_REFS, north)),
        field("Units", select("dunits", RANGE_UNITS, units)),
      );
    }
    if (kind === "route") rows.push(field("Travel", select("dmethod", ROUTE_METHODS, ROUTE_METHODS[0])));
    rows.push(
      field("Remarks", input("drem", existing ? existing.remarks || "" : "")),
      field("Keep for", select("dmin", KEEP_CHOICES, DEFAULT_KEEP_MINUTES)),
    );
    return rows;
  }

  // Reads the drawing form into the body the drawing endpoint takes.
  function drawingRequest(kind, geometry, existing, f) {
    const meta = DRAW_KINDS[kind];
    const hex = f.querySelector('input[name="dcolor"]:checked').value;
    const rangeBearing = kind === "range-bearing";
    return Object.assign({}, geometry, {
      uid: existing ? existing.uid : undefined,
      kind: kind,
      name: val(f, "dname"),
      stroke: argbOf(hex, OPAQUE_PERCENT),
      fill: meta.filled ? argbOf(hex, meta.fillPercent || num(f, "dfill")) : undefined,
      weight: num(f, "dweight"),
      style: val(f, "dstyle"),
      labels: meta.labels ? val(f, "dlabels") : false,
      northRef: rangeBearing ? num(f, "dnorth") : 0,
      units: rangeBearing ? num(f, "dunits") : 0,
      method: kind === "route" ? val(f, "dmethod") : undefined,
      remarks: val(f, "drem"),
      minutes: num(f, "dmin"),
    });
  }

  // Asks for a dropped point's name and sends it to every device.
  function markerForm(choice, lat, lon) {
    const heading = input("mcourse", "0", { type: "number", min: 0, max: 360, step: 1, inputmode: "numeric" });
    const f = h(
      "form",
      { class: "grid" },
      field("Name", input("mname", choice.name(), { required: true })),
      field("Position", h("span", { class: "mono" }, toMGRS(lat, lon) + "  " + fmtCoord(lat, lon))),
      choice.model ? field("Heading", heading, "Degrees from true north") : null,
      field("Remarks", input("mrem", "")),
      field("Keep for", select("mmin", KEEP_CHOICES, DEFAULT_KEEP_MINUTES)),
    );
    const place = async () => {
      await api("POST", "/api/markers", {
        name: val(f, "mname"),
        type: choice.type,
        icon: choice.icon,
        color: choice.color,
        model: choice.model,
        box: choice.box,
        course: choice.model ? num(f, "mcourse") : undefined,
        lat: lat,
        lon: lon,
        remarks: val(f, "mrem"),
        minutes: num(f, "mmin"),
      });
      if (choice.placed) choice.placed();
      toast("Marker sent to all devices");
    };
    modal("New marker", f, [{ label: "Cancel" }, { label: "Place marker", primary: true, run: place }]);
  }

  // Asks for a drawing's name and style and sends it, or saves changes to an existing drawing.
  function drawingForm(map, kind, geometry, existing, startName) {
    const f = h("form", { class: "grid" }, drawingFormRows(kind, existing, startName));
    const keepsColor = kind !== "route" && !DRAW_KINDS[kind].color;
    const send = async () => {
      const body = drawingRequest(kind, geometry, existing, f);
      if (keepsColor) store("draw-color", f.querySelector('input[name="dcolor"]:checked').value);
      await api("POST", "/api/drawings", body);
      toast(existing ? "Drawing updated on all devices" : "Drawing sent to all devices");
    };
    const clearSketch = () => {
      map.sketch = null;
      map.draw();
    };
    const actions = [{ label: "Cancel" }, { label: existing ? "Save" : "Send", primary: true, run: send }];
    modal(existing ? "Edit drawing" : "New drawing", f, actions, clearSketch);
  }

  function iconChoice(set, ic, placePoint) {
    const path = set.uid + "/" + ic.group + "/" + ic.name;
    const name = ic.name.replace(/\.[a-z]+$/i, "");
    const choice = {
      type: ic.type || "a-u-G",
      icon: path,
      color: OPAQUE_WHITE_ARGB,
      name: () => nextNumberedName(name),
    };
    return h(
      "button",
      {
        type: "button",
        class: "icon-choice",
        title: name,
        "aria-label": name,
        "data-close": "",
        onclick: () => placePoint(choice),
      },
      h("img", { src: TakPoints.iconUrl(path), alt: "", loading: "lazy", width: 24, height: 24 }),
    );
  }

  // One icon set: one of its groups or a search, and the matching icons.
  function iconSetPicker(set, placePoint) {
    const groupSel = h("select", { id: "iconset-group", "aria-label": "Group" });
    const search = h("input", { type: "search", placeholder: "Search icons", "aria-label": "Search icons" });
    const grid = h("div", { class: "icon-grid" });
    const groups = [...new Set(set.icons.map((ic) => ic.group))].sort();
    groupSel.append(...groups.map((g) => h("option", { value: g }, g || "-")));
    const fillIcons = () => {
      const words = search.value.trim().toLowerCase();
      const matches = (ic) => (words ? ic.name.toLowerCase().includes(words) : ic.group === groupSel.value);
      clear(grid).append(...set.icons.filter(matches).map((ic) => iconChoice(set, ic, placePoint)));
    };
    groupSel.addEventListener("change", fillIcons);
    search.addEventListener("input", fillIcons);
    fillIcons();
    return h("div", { class: "iconset-pick" }, h("div", { class: "iconset-row" }, groupSel, search), grid);
  }

  // Loads the list of icon sets once and keeps it, with the error when it could not load.
  function loadIconSets(cache) {
    if (cache.sets) return Promise.resolve(cache.sets);
    return api("GET", "/api/iconsets")
      .then((sets) => {
        cache.sets = sets;
        return sets;
      })
      .catch((e) => {
        cache.error = e.message;
      });
  }

  function checkedHex(group) {
    return group.querySelector("input:checked").value;
  }

  function markerChoice(aff, subtype, placePoint) {
    const type = "a-" + aff.code + "-" + subtype;
    const choice = {
      type: type,
      icon: "COT_MAPPING_2525C/a-" + aff.code + "/" + type,
      color: OPAQUE_WHITE_ARGB,
      name: () => timeStampedName(aff.letter),
    };
    return choiceButton(pointSwatch({ type: type }), aff.title, () => placePoint(choice));
  }

  // ATAK's Markers palette: the four affiliations of one subtype, such as a hostile tank.
  function markersPalette(placePoint) {
    const subtype = select("marker-subtype", MARKER_SUBTYPES, stored("marker-subtype", DEFAULT_MARKER_SUBTYPE));
    subtype.setAttribute("aria-label", TR("Subtype"));
    const grid = h("div", { class: "point-grid" });
    const fill = () => clear(grid).append(...AFFILIATIONS.map((aff) => markerChoice(aff, subtype.value, placePoint)));
    subtype.addEventListener("change", () => {
      store("marker-subtype", subtype.value);
      fill();
    });
    fill();
    return h("div", { class: "drop-form" }, grid, subtype);
  }

  function battlePositionSwatch() {
    return h("span", { class: "bpha-swatch", "aria-hidden": "true" });
  }

  function missionChoice([type, title], placePoint, drawAt) {
    if (type === "bpha") {
      const choice = {
        name: () => nextNumberedName(DRAW_KINDS.bpha.name),
        picture: battlePositionSwatch,
        place(lat, lon) {
          drawAt("bpha", { points: [[lat, lon]] }, this.name());
        },
      };
      return choiceButton(battlePositionSwatch(), title, () => placePoint(choice));
    }
    const choice = { type: type, color: OPAQUE_WHITE_ARGB, name: () => timeStampedName(S.me.user) };
    return choiceButton(pointSwatch({ type: type }), title, () => placePoint(choice));
  }

  function spotChoice([title, hex], placePoint) {
    const argb = String(argbOf(hex, OPAQUE_PERCENT));
    const spot = { type: SPOT_TYPE, icon: "COT_MAPPING_SPOTMAP/" + SPOT_TYPE + "/" + argb, color: argb };
    const choice = Object.assign({ name: () => nextNumberedName(title.charAt(0)) }, spot);
    return choiceButton(pointSwatch(spot), title, () => placePoint(choice));
  }

  function labelChoice(placePoint) {
    const choice = {
      type: SPOT_TYPE,
      icon: "COT_MAPPING_SPOTMAP/" + SPOT_TYPE + "/LABEL",
      color: OPAQUE_WHITE_ARGB,
      name: () => nextNumberedName(""),
    };
    const picture = h("span", { class: "label-swatch", "aria-hidden": "true" }, "Aa");
    return choiceButton(picture, "Label", () => placePoint(choice));
  }

  function vehicleChoice(m, settings, placePoint) {
    const pick = () => {
      const hex = checkedHex(settings.colors);
      store("vehicle-color", hex);
      placePoint({
        type: "u-d-v-m",
        model: { name: m.name, category: m.group, outline: settings.outline.checked, height: m.height },
        color: String(argbOf(hex, OPAQUE_PERCENT)),
        name: () => m.name,
      });
    };
    const picture = h("canvas", { class: "vehicle-swatch", "aria-hidden": "true" });
    const ratio = window.devicePixelRatio || 1;
    picture.width = picture.height = Math.round(VEHICLE_SWATCH_PX * ratio);
    const ctx = picture.getContext("2d");
    ctx.scale(ratio, ratio);
    Vehicles.swatch(ctx, m.name, VEHICLE_SWATCH_PX);
    return choiceButton(picture, m.name, pick);
  }

  // ATAK's Vehicle Models palette: a group of models drawn at their real size, in a color or as outlines.
  function vehiclePalette(placePoint) {
    const group = select(
      "vehicle-group",
      Vehicles.groups.map((g) => [g, g]),
      stored("vehicle-group", DEFAULT_VEHICLE_GROUP),
    );
    group.setAttribute("aria-label", TR("Vehicle group"));
    const outlineRow = checkbox("vehicle-outline", stored("vehicle-outline", "off") === "on", "Outline only");
    const settings = {
      colors: colorChoice("vehicle-color", stored("vehicle-color", DEFAULT_VEHICLE_COLOR)),
      outline: outlineRow.querySelector("input"),
    };
    settings.outline.addEventListener("change", () =>
      store("vehicle-outline", settings.outline.checked ? "on" : "off"),
    );
    const grid = h("div", { class: "point-grid vehicle-grid" });
    const fill = () =>
      clear(grid).append(...Vehicles.list(group.value).map((m) => vehicleChoice(m, settings, placePoint)));
    group.addEventListener("change", () => {
      store("vehicle-group", group.value);
      fill();
    });
    fill();
    return h(
      "div",
      { class: "drop-form" },
      h("div", { class: "iconset-row" }, group, outlineRow),
      settings.colors,
      grid,
    );
  }

  // ATAK's Reference Point palette: name boxes in chosen colors, named by the prefix and index.
  function referencePalette(placePoint, naming, close) {
    const background = colorChoice("ref-bg", stored("ref-bg", DEFAULT_REFERENCE_BACKGROUND));
    const text = colorChoice("ref-fg", stored("ref-fg", DEFAULT_REFERENCE_TEXT));
    const start = () => {
      if (!naming.isSet()) {
        toast("Set a prefix and an index first, such as A and 1", true);
        return;
      }
      const backgroundHex = checkedHex(background);
      const textHex = checkedHex(text);
      store("ref-bg", backgroundHex);
      store("ref-fg", textHex);
      const box = { background: argbOf(backgroundHex, OPAQUE_PERCENT), text: argbOf(textHex, OPAQUE_PERCENT) };
      const picture = () =>
        h("span", { class: "label-swatch", style: "background:#" + backgroundHex + ";color:#" + textHex }, "A1");
      close();
      placePoint({ type: SPOT_TYPE, color: String(box.background), box: box, name: () => "", picture: picture });
    };
    return h(
      "div",
      { class: "drop-form" },
      h("div", { class: "drop-label" }, "Background"),
      background,
      h("div", { class: "drop-label" }, "Text"),
      text,
      h("button", { type: "button", class: "primary small", onclick: start }, "Place reference point"),
    );
  }

  // The dropper's prefix and index, which ATAK uses in place of a point's usual name and counts up.
  function dropNaming(palette) {
    const prefixKey = "drop-prefix-" + palette;
    const indexKey = "drop-index-" + palette;
    const prefix = input("drop-prefix", stored(prefixKey, ""), { placeholder: "Prefix", "aria-label": "Name prefix" });
    const index = input("drop-index", stored(indexKey, ""), {
      placeholder: "Index",
      "aria-label": "Starting number",
      inputmode: "numeric",
    });
    prefix.addEventListener("input", () => store(prefixKey, prefix.value));
    index.addEventListener("input", () => store(indexKey, index.value));
    const isSet = () => prefix.value.trim() !== "" && /^\d+$/.test(index.value.trim());
    return {
      row: h("div", { class: "drop-naming" }, prefix, index),
      isSet: isSet,
      // Gives a choice the prefixed name while one is set, and counts the index up once the point is placed.
      apply(choice) {
        if (!isSet()) return choice;
        const name = prefix.value.trim() + " " + index.value.trim();
        const placed = () => store(indexKey, String(Number(index.value.trim()) + 1));
        return Object.assign({}, choice, { name: () => name, placed: placed });
      },
    };
  }

  function paletteBody(key, place, naming, tools, close) {
    if (key === "markers") return markersPalette(place);
    if (key === "mission")
      return h(
        "div",
        { class: "point-grid" },
        MISSION_POINTS.map((item) => missionChoice(item, place, tools.drawAt)),
      );
    if (key === "spot")
      return h(
        "div",
        { class: "point-grid" },
        DRAW_COLORS.map((color) => spotChoice(color, place)),
        labelChoice(place),
      );
    if (key === "vehicles") return vehiclePalette(place);
    if (key === "reference") return referencePalette(place, naming, close);
    const set = (tools.cache.sets || []).find((s) => ICONSET_PALETTE + s.uid === key);
    if (set) return iconSetPicker(set, place);
    return h("p", { class: "hint" }, tools.cache.error || "Loading icon sets");
  }

  // ATAK's point dropper: one palette at a time, from the built-in palettes and the uploaded icon sets.
  function pointDropper(tools, close) {
    const paletteSel = h("select", { id: "drop-palette", "aria-label": "Palette" });
    const namingSlot = h("div");
    const body = h("div", { class: "drop-body" });
    const fillPalettes = () => {
      const wanted = stored("drop-palette", DEFAULT_PALETTE);
      const sets = tools.cache.sets || [];
      const options = PALETTES.concat(sets.map((set) => [ICONSET_PALETTE + set.uid, set.name]));
      clear(paletteSel).append(...options.map(([v, t]) => h("option", { value: v, selected: v === wanted }, t)));
      if (tools.cache.sets && !sets.length)
        paletteSel.append(h("option", { disabled: true }, "No icon sets uploaded yet"));
    };
    const render = () => {
      const naming = dropNaming(paletteSel.value);
      const place = (choice) => tools.placePoint(naming.apply(choice));
      clear(namingSlot).append(naming.row);
      clear(body).append(paletteBody(paletteSel.value, place, naming, tools, close));
    };
    paletteSel.addEventListener("change", () => {
      store("drop-palette", paletteSel.value);
      render();
    });
    fillPalettes();
    render();
    if (!tools.cache.sets)
      loadIconSets(tools.cache).then(() => {
        fillPalettes();
        render();
      });
    return h("div", { class: "tools-pop" }, h("div", { class: "drop-head" }, paletteSel), namingSlot, body);
  }

  // Moves the map to a typed MGRS reference or latitude and longitude.
  function goToForm(map, close) {
    const q = h("input", {
      type: "search",
      id: "goto-q",
      placeholder: "MGRS or latitude, longitude",
      "aria-label": "Position",
      autocomplete: "off",
    });
    const status = h("div", { class: "hint", role: "status" });
    const submit = async (ev) => {
      ev.preventDefault();
      try {
        const r = await api("GET", "/api/goto?q=" + enc(q.value));
        map.setView(r.lat, r.lon, Math.max(map.zoom, GO_TO_ZOOM));
        close();
      } catch (e) {
        status.textContent = e.message;
      }
    };
    return h(
      "form",
      { class: "goto-pop", onsubmit: submit },
      h("label", { for: "goto-q" }, "Go to"),
      h("div", { class: "goto-row" }, q, h("button", { type: "submit", class: "primary small" }, "Go")),
      status,
    );
  }

  function railButton(label, ic, onclick) {
    return h(
      "button",
      { type: "button", class: "icon-only rail-btn", title: label, "aria-label": label, onclick: onclick },
      icon(ic, ICON_SIZE_PX.toolbar),
    );
  }

  // A map tool that opens as a panel down the right of the map below the toolbar, as ATAK's tools do.
  function railFlyout(label, ic, build, bounds) {
    const button = railButton(label, ic, null);
    const closeButton = h(
      "button",
      {
        type: "button",
        class: "icon-only ghost small",
        title: "Close",
        "aria-label": "Close " + label,
        "data-close": "",
      },
      icon("close", 16),
    );
    const panel = (close) => [
      h("div", { class: "panel-head" }, h("span", { class: "panel-title" }, label), closeButton),
      h("div", { class: "panel-body" }, build(close)),
    ];
    popover(button, panel, "tool-panel", bounds);
    return button;
  }

  // The pointer handlers that feed map input into a sketch while it is drawn.
  function sketchPointer(sketch, refresh, onTap) {
    const then = (change) => (lat, lon) => {
      change(lat, lon);
      refresh();
    };
    return {
      drags: sketch.drags,
      tap: onTap,
      hover: then((lat, lon) => sketch.hover(lat, lon)),
      dragStart: then((lat, lon) => sketch.startStroke(lat, lon)),
      drag: then((lat, lon) => sketch.extendStroke(lat, lon)),
      dragEnd: then(() => sketch.endStroke()),
    };
  }

  // Starts drawing one kind of shape, with a live preview and readout until the drawing form opens.
  function startDrawing(map, kind, controls) {
    const startHex = kind === "route" ? DEFAULT_ROUTE_COLOR : stored("draw-color", DEFAULT_DRAW_COLOR);
    const sketch = new MapSketch.Sketch(kind, {
      stroke: cssOf(startHex, OPAQUE_PERCENT),
      fill: DRAW_KINDS[kind].filled ? cssOf(startHex, DEFAULT_FILL_PERCENT) : "",
      width: DEFAULT_LINE_WEIGHT,
      dash: "solid",
      northRef: "magnetic",
      units: "metric",
    });
    let declination = null;
    const readout = h("span", { class: "hint-measure mono" });
    const undoBtn = h("button", { type: "button", class: "small", onclick: () => session.undo() }, "Undo");
    const finishBtn = h(
      "button",
      { type: "button", class: "small primary", onclick: () => session.finish() },
      "Finish",
    );
    const magnetic = (trueBearing) => {
      if (declination === null) return trueBearing;
      return MapSketch.normalizeDegrees(trueBearing - declination);
    };
    const refresh = () => {
      map.sketch = { marker: sketch.preview(magnetic), handles: sketch.handles() };
      readout.textContent = sketchReadout(sketch.measure());
      finishBtn.disabled = !sketch.ready();
      undoBtn.disabled = sketch.isEmpty();
      map.draw();
    };
    const session = {
      undo: () => {
        sketch.undo();
        refresh();
      },
      finish: () => {
        if (!sketch.ready()) return;
        controls.stop();
        drawingForm(map, kind, sketch.geometry(), null);
      },
    };
    const loadDeclination = (lat, lon) =>
      api("GET", "/api/declination?lat=" + lat + "&lon=" + lon)
        .then((r) => {
          declination = r.declination;
          refresh();
        })
        .catch(() => {});
    const onTap = (lat, lon) => {
      if (kind === "range-bearing" && sketch.isEmpty()) loadDeclination(lat, lon);
      if (sketch.tap(lat, lon)) session.finish();
      else refresh();
    };
    const handFinished = !MapSketch.TOOLS[kind].taps;
    controls.begin(session, DRAW_KINDS[kind].help, [readout, undoBtn, handFinished ? finishBtn : null]);
    map.tool = sketchPointer(sketch, refresh, onTap);
    refresh();
  }

  // The map's ATAK tools: go to, the point dropper, drawing, range and bearing, and routes.
  function buildMapTools(map, canvas, hint) {
    let active = null;
    const iconsetCache = { sets: null, error: "" };

    const stop = () => {
      map.tool = null;
      canvas.classList.remove("placing");
      hint.hidden = true;
      clear(hint);
      active = null;
      document.removeEventListener("keydown", onKey);
      S.modals.delete(cancel);
    };
    const cancel = () => {
      stop();
      map.sketch = null;
      map.draw();
    };
    const onKey = (ev) => {
      if (!active || (ev.target.closest && ev.target.closest("input,textarea,select"))) return;
      const undoKey = ev.key === "Backspace" || (ev.key === "z" && (ev.ctrlKey || ev.metaKey));
      if (ev.key === "Escape") cancel();
      else if (ev.key === "Enter" && active.finish) active.finish();
      else if (undoKey && active.undo) {
        ev.preventDefault();
        active.undo();
      }
    };
    const begin = (session, text, extras) => {
      cancel();
      active = session;
      canvas.classList.add("placing");
      document.addEventListener("keydown", onKey);
      S.modals.add(cancel);
      clear(hint).append(
        h("span", { class: "hint-text" }, text),
        ...extras.filter(Boolean),
        h("button", { type: "button", class: "small", onclick: cancel }, "Cancel"),
      );
      hint.hidden = false;
    };

    const placePoint = (choice) => {
      const swatch = choice.picture ? choice.picture() : pointSwatch(choice);
      begin({}, "Select a spot on the map to place the marker", [swatch]);
      map.tool = {
        drags: false,
        tap: (lat, lon) => {
          stop();
          if (choice.place) choice.place(lat, lon);
          else markerForm(choice, lat, lon);
        },
        hover: () => {},
      };
    };
    const drawAt = (kind, geometry, name) => drawingForm(map, kind, geometry, null, name);

    const draw = (kind) => startDrawing(map, kind, { begin: begin, stop: stop });

    const toolList = (kinds) =>
      h(
        "div",
        { class: "menu-list tool-list" },
        kinds.map((kind) =>
          h("button", { type: "button", "data-close": "", onclick: () => draw(kind) }, DRAW_KINDS[kind].title),
        ),
      );

    return {
      buttons: [
        railFlyout("Go to coordinates", "crosshair", (close) => goToForm(map, close), canvas),
        railFlyout(
          "Add marker",
          "pin",
          (close) => pointDropper({ cache: iconsetCache, placePoint: placePoint, drawAt: drawAt }, close),
          canvas,
        ),
        railFlyout("Draw", "shapes", () => toolList(SHAPE_TOOLS), canvas),
        railFlyout("Range and bearing", "ruler", () => toolList(RANGE_TOOLS), canvas),
        railButton("Route", "route", () => draw("route")),
      ],
      cancel: cancel,
      editDrawing: (v) => drawingForm(map, v.shape.bpha ? "bpha" : v.shape.kind, drawingGeometry(v), v),
    };
  }

  function buildOps(onDock) {
    const canvas = h("canvas", {
      class: "map-canvas",
      role: "application",
      "aria-label": "Map. Drag to pan, scroll or pinch to zoom.",
    });
    const infoBox = h("div", { class: "map-info" });
    const cursorEl = h("div", { class: "hud-cursor", title: "Map center, or the pointer when it is over the map" });
    const countLine = h("div", { class: "hud-count" });
    const attr = h("div", { class: "map-attr" });
    const hint = h("div", { class: "map-hint", hidden: true, role: "status" });
    let style = stored("map-style", defaultMapStyle());
    let symbology = stored("map-symbols", "2525");
    let usersAsSymbols = stored("map-users-as-symbols", "on") === "on";
    let showTracks = false;
    let tileLayers = [];
    let fitted = false;
    const mapLook = () => {
      const googleType = googleMapType(style);
      if (googleType) return ["none", googleType.isImagery];
      if (style.startsWith("layer:")) return ["none", isDarkNow()];
      let s = style;
      if (style === "auto") s = isDarkNow() ? "dark" : "light";
      if (s === "dark") return ["grayscale(1) invert(1) brightness(0.86) contrast(0.92)", true];
      if (s === "light") return ["grayscale(1) contrast(1.02)", false];
      return ["none", isDarkNow()];
    };
    const [tf, dk] = mapLook();
    const map = new SlippyMap(canvas, { lat: 20, lon: 0, zoom: 3, tileFilter: tf, dark: dk });
    map.symbology = symbology;
    map.usersAsSymbols = usersAsSymbols;
    const applyBase = () => {
      const googleType = googleMapType(style);
      if (googleType) {
        map.setTileUrl(googleTileUrl(googleType), GOOGLE_TILE_SUBDOMAINS);
        attr.textContent = TR("Map data © Google");
        return;
      }
      const tileLayer = tileLayers.find((layer) => "layer:" + layer.uid === style);
      let url = S.me.tileUrl || "";
      if (style === OSM_STYLE) url = STOCK_TILE_URL;
      else if (tileLayer) url = tileLayer.url;
      map.setTileUrl(url);
      attr.textContent = url.includes("openstreetmap") ? TR("Map data © OpenStreetMap contributors") : "";
    };
    applyBase();
    api("GET", "/Marti/api/maplayers/all")
      .then((r) => {
        tileLayers = ((r && r.data) || []).filter(
          (l) => l.enabled !== false && /\{z\}/.test(l.url || "") && l.type !== "WMS",
        );
        if (style.startsWith("layer:") && tileLayers.some((l) => "layer:" + l.uid === style)) {
          applyBase();
          map.setStyle(...mapLook());
        }
      })
      .catch(() => {});

    const tools = buildMapTools(map, canvas, hint);
    const tracksBtn = railButton("Tracks (last hour)", "trail", () => {
      showTracks = !showTracks;
      tracksBtn.setAttribute("aria-pressed", String(showTracks));
      loadTracks();
    });
    tracksBtn.setAttribute("aria-pressed", "false");
    const rail = h(
      "div",
      { class: "rail", role: "toolbar", "aria-label": "Map tools", "aria-orientation": "horizontal" },
      h(
        "div",
        { class: "rail-group" },
        railButton("Zoom in", "plus", () => map.zoomAt(1)),
        railButton("Zoom out", "minus", () => map.zoomAt(-1)),
        railButton("Show all", "fit", () => fitAll(true)),
      ),
      h("div", { class: "rail-group" }, tools.buttons),
      h("div", { class: "rail-group" }, tracksBtn),
    );

    const baseMapGroups = () => {
      const groups = [
        {
          title: "Google",
          choices: GOOGLE_MAP_TYPES.map((mapType) => ({
            style: GOOGLE_STYLE_PREFIX + mapType.code,
            title: mapType.title,
          })),
        },
        { title: "OpenStreetMap", choices: [{ style: OSM_STYLE, title: "OpenStreetMap" }] },
        {
          title: "Server map",
          choices: [
            { style: "auto", title: "Match theme" },
            { style: "dark", title: "Dark" },
            { style: "light", title: "Light" },
            { style: "color", title: "Color" },
          ],
        },
      ];
      if (tileLayers.length)
        groups.push({
          title: "Map layers",
          choices: tileLayers.map((layer) => ({ style: "layer:" + layer.uid, title: layer.name })),
        });
      return groups;
    };
    const baseMapList = () =>
      h(
        "div",
        { class: "menu-list", role: "group", "aria-label": "Base map" },
        baseMapGroups().map((group) => [
          h("div", { class: "menu-group" }, group.title),
          group.choices.map((choice) =>
            h(
              "button",
              {
                type: "button",
                "aria-pressed": String(choice.style === style),
                "data-close": "1",
                onclick: () => chooseStyle(choice.style),
              },
              icon("check", 16),
              h("span", { class: "t" }, choice.title),
            ),
          ),
        ]),
      );
    const baseBtn = h(
      "button",
      { type: "button", class: "ghost", title: "Base map and symbols" },
      icon("layers", 16),
      h("span", { class: "lbl" }, "Base map"),
      icon("chevron", 12),
    );
    popover(
      baseBtn,
      () => {
        const sym = checkbox("milsym", symbology !== "simple", "MIL-STD-2525 symbols");
        sym.querySelector("input").addEventListener("change", (ev) => {
          symbology = ev.target.checked ? "2525" : "simple";
          map.symbology = symbology;
          store("map-symbols", symbology);
          map.draw();
        });
        const users = checkbox("users-as-symbols", usersAsSymbols, "Show users as symbols");
        users.querySelector("input").addEventListener("change", (ev) => {
          usersAsSymbols = ev.target.checked;
          map.usersAsSymbols = usersAsSymbols;
          store("map-users-as-symbols", usersAsSymbols ? "on" : "off");
          map.draw();
        });
        return h(
          "div",
          { class: "layers-pop" },
          baseMapList(),
          h("div", { class: "menu-group" }, "Symbols"),
          sym,
          users,
          h("div", { class: "pop-label" }, "Affiliation"),
          h(
            "div",
            { class: "legend" },
            [
              ["#80e0ff", "Friendly"],
              ["#ff8080", "Hostile"],
              ["#aaffaa", "Neutral"],
              ["#ffff80", "Unknown"],
              ["#ff4d4f", "Emergency"],
            ].map(([c, t]) => h("span", null, h("i", { style: "background:" + c }), t)),
          ),
        );
      },
      "right",
    );
    const chooseStyle = (nextStyle) => {
      style = nextStyle;
      store("map-style", style);
      applyBase();
      map.setStyle(...mapLook());
    };

    const scaleLabel = h("span", { class: "label" });
    const scaleBar = h(
      "div",
      { class: "hud-scale", style: "width:" + SCALE_BAR_PX + "px" },
      h("span", { class: "line" }),
      scaleLabel,
    );
    const updateScale = () => {
      scaleLabel.textContent = scaleText(SCALE_BAR_PX / map.metersToPx(map.lat, 1));
    };

    const mapTop = h("div", { class: "map-top" }, rail, hint);
    const stage = h(
      "div",
      { class: "stage" },
      canvas,
      mapTop,
      infoBox,
      scaleBar,
      h("div", { class: "hud-coords" }, cursorEl, countLine),
      attr,
    );

    // Keeps tool panels and the details box below the toolbar and hint, which wrap onto more rows on narrow screens.
    const mapTopWatch = new ResizeObserver(() => {
      const below = mapTop.getBoundingClientRect().bottom - stage.getBoundingClientRect().top + MAP_TOP_GAP_PX;
      stage.style.setProperty("--map-top", Math.max(below, MAP_TOP_GAP_PX) + "px");
    });
    mapTopWatch.observe(mapTop);

    let shownPos = "";
    const showPos = (lat, lon) => {
      const latLon = lat.toFixed(5) + ", " + lon.toFixed(5);
      if (latLon === shownPos) return;
      shownPos = latLon;
      clear(cursorEl).append(h("b", null, toMGRS(lat, lon) || "-"), h("span", null, latLon));
    };
    map.onmove = showPos;
    map.onview = () => {
      updateScale();
      if (map.pointerPx) showPos(...map.toLatLon(map.pointerPx[0], map.pointerPx[1]));
      else showPos(map.lat, map.lon);
    };
    canvas.addEventListener("pointerleave", () => showPos(map.lat, map.lon));

    const markers = () => {
      const out = [];
      for (const v of S.events.values()) {
        if (!isLive(v)) continue;
        const start = firstShapePoint(v.shape);
        if (v.lat === 0 && v.lon === 0 && !start) continue;
        if (!v.type || v.type.startsWith("t-") || v.type.startsWith("b-t-f") || v.type.startsWith("b-f-t")) continue;
        const [lat, lon] = v.lat === 0 && v.lon === 0 ? start : [v.lat, v.lon];
        out.push({
          uid: v.uid,
          lat: lat,
          lon: lon,
          label: v.callsign || "",
          kind: v.shape ? "shape" : SlippyMap.affiliation(v.type),
          shape: v.shape,
          type: v.type,
          course: v.course,
          speed: v.speed,
          v: v,
        });
      }
      return out;
    };
    const redraw = () => {
      const m = markers();
      map.setMarkers(m);
      countLine.textContent = TR(m.length + " on map");
    };
    const fitAll = (force) => {
      if (map.fit(markers(), MAX_FIT_ZOOM) || force) fitted = true;
    };
    const loadTracks = async () => {
      if (!showTracks) {
        map.setTracks([]);
        return;
      }
      try {
        const t = await api("GET", "/api/tracks?minutes=60");
        map.setTracks(Object.values(t).map((x) => ({ points: x.points })));
      } catch (e) {
        fail(e);
      }
    };
    const showInfo = (m) => {
      clear(infoBox);
      if (!m) {
        infoBox.classList.remove("show");
        return;
      }
      const v = S.events.get(m.uid) || m.v;
      if (!v) return;
      infoBox.classList.add("show");
      const closeInfo = () => {
        map.selected = "";
        showInfo(null);
        map.draw();
        renderDock();
      };
      infoBox.append(
        h(
          "div",
          { class: "info-head" },
          h("b", null, v.callsign || v.uid),
          h(
            "button",
            {
              type: "button",
              class: "icon-only ghost small",
              title: "Close",
              "aria-label": "Close",
              onclick: closeInfo,
            },
            icon("close", 16),
          ),
        ),
        kv([
          ["MGRS", h("span", { class: "mono" }, toMGRS(v.lat, v.lon) || "-")],
          ["Position", h("span", { class: "mono" }, fmtCoord(v.lat, v.lon))],
          ["Altitude", v.hae && v.hae < UNKNOWN_ALTITUDE_METERS ? Math.round(v.hae) + " m" : "-"],
          ["Type", h("span", { class: "mono" }, v.type)],
          [
            "Team",
            v.team &&
              h("span", { class: "team" }, h("i", { class: "sw", style: "background:" + teamColor(v.team) }), v.team),
          ],
          ["Updated", fmtAgo(v.time)],
          ["Stale", fmtTime(v.stale)],
          ["Remarks", v.remarks],
          ...shapeRows(v),
          ...medevacRows(v.medevac),
          ["UID", h("span", { class: "mono small break" }, v.uid)],
        ]),
        ...(v.image
          ? [
              h(
                "a",
                { href: "/api/cot/" + enc(v.uid) + "/image", target: "_blank", rel: "noopener", class: "cot-image" },
                h("img", {
                  src: "/api/cot/" + enc(v.uid) + "/image",
                  alt: TR("Image attached to " + (v.callsign || v.uid)),
                  loading: "lazy",
                }),
              ),
            ]
          : []),
        h(
          "div",
          { class: "toolbar" },
          (v.type || "").startsWith("a-")
            ? h("a", { class: "button small", href: "#/chat/" + enc(v.callsign || v.uid) }, icon("chat", 16), "Message")
            : null,
          S.me.admin && !v.uid.startsWith("ANDROID") && !(v.type || "").startsWith("b-a")
            ? btn(
                S.repeated && S.repeated.has(v.uid) ? "Stop repeating" : "Repeat",
                async () => {
                  try {
                    if (S.repeated && S.repeated.has(v.uid)) {
                      await api("DELETE", "/api/repeated/" + enc(v.uid));
                      S.repeated.delete(v.uid);
                      toast("No longer repeated");
                    } else {
                      await api("POST", "/api/repeated/" + enc(v.uid));
                      (S.repeated = S.repeated || new Set()).add(v.uid);
                      toast("Sent to every device that connects, and again every minute");
                    }
                    showInfo(m);
                  } catch (e) {
                    fail(e);
                  }
                },
                "small",
              )
            : null,
          v.shape && DRAW_KINDS[v.shape.kind] ? btn("Edit", () => tools.editDrawing(v), "small", "edit") : null,
          btn(
            "Delete",
            () =>
              confirmAction(
                "Delete " + (v.callsign || v.uid),
                "Remove this item from the map on all connected devices?",
                "Delete",
                async () => {
                  await api("DELETE", "/api/cot/" + enc(v.uid));
                  S.events.delete(v.uid);
                  closeInfo();
                  redraw();
                },
              ),
            "small danger",
          ),
        ),
      );
    };
    map.onselect = (m) => {
      showInfo(m);
      renderDock();
    };

    const panel = h("aside", { class: "dock", id: "dock", "aria-label": "Contacts and markers" });
    let dockOpen = window.innerWidth >= WIDE_SCREEN_PX && stored("dock", "1") === "1";
    let dockTab = stored("dock-tab", "contacts");
    let scope = "live";
    let filter = "";
    let clients = [];
    let devices = null;
    let renderTimer = null;
    const collapsed = new Set(stored("dock-collapsed", "").split("|").filter(Boolean));
    const tabBtn = (id, label) =>
      h(
        "button",
        {
          type: "button",
          role: "tab",
          "data-tab": id,
          onclick: () => ((dockTab = id), store("dock-tab", id), renderDock()),
        },
        h("span", null, label),
        h("span", { class: "n" }),
      );
    const tabC = tabBtn("contacts", "Contacts");
    const tabM = tabBtn("markers", "Markers");
    const q = h("input", {
      type: "search",
      placeholder: "Filter",
      "aria-label": "Filter contacts and markers",
      autocomplete: "off",
      spellcheck: "false",
    });
    q.addEventListener("input", () => {
      filter = q.value.trim();
      renderDock();
    });
    const scopeBtn = (id, label, title) =>
      h(
        "button",
        {
          type: "button",
          "data-scope": id,
          title: title,
          onclick: () => {
            scope = id;
            if (id === "all") loadDevices();
            renderDock();
          },
        },
        label,
      );
    const seg = h(
      "div",
      { class: "seg", role: "group", "aria-label": "Show" },
      scopeBtn("live", "Live", "Connected now"),
      scopeBtn("all", "All", "Include devices that are offline"),
    );
    const list = h("div", { class: "dock-list" });
    panel.append(
      h(
        "div",
        { class: "dock-tabs", role: "tablist" },
        tabC,
        tabM,
        h("span", { class: "spacer" }),
        h(
          "button",
          {
            type: "button",
            class: "icon-only ghost small dock-close",
            title: "Close",
            "aria-label": "Close contacts",
            onclick: () => setDock(false),
          },
          icon("close", 16),
        ),
      ),
      h("div", { class: "dock-tools" }, h("div", { class: "q" }, icon("search", 15), q), seg),
      list,
    );

    const AFF = { friend: "Friendly", hostile: "Hostile", neutral: "Neutral", unknown: "Unknown" };
    const posOf = (v) => {
      if (!v) return null;
      if (!(v.lat === 0 && v.lon === 0) && Number.isFinite(v.lat)) return [v.lat, v.lon];
      return firstShapePoint(v.shape);
    };
    const focusItem = (it) => {
      const v = it.uid && S.events.get(it.uid);
      const p = posOf(v) || (it.lat || it.lon ? [it.lat, it.lon] : null);
      if (!p) return;
      map.setView(p[0], p[1], Math.max(map.zoom, STREET_ZOOM));
      fitted = true;
      if (v) {
        map.selected = v.uid;
        showInfo({ uid: v.uid, v: v });
      }
      map.draw();
      if (S.page !== "map") location.hash = "#/map";
      if (window.innerWidth < WIDE_SCREEN_PX) setDock(false);
      renderDock();
    };
    const senderName = (uid) => {
      const v = S.events.get(uid);
      if (v && v.callsign) return v.callsign;
      const c = clients.find((c) => c.info && c.info.uid === uid);
      return c ? c.info.callsign || c.name || c.user || uid : "";
    };
    const focusAlert = (alert) => {
      const from = alertSender(alert);
      const sender = from && S.events.get(from);
      if (!sender) return focusItem({ uid: alert.uid, lat: alert.lat, lon: alert.lon });
      if (window.innerWidth >= WIDE_SCREEN_PX) {
        dockTab = "contacts";
        store("dock-tab", dockTab);
        if (!dockOpen) setDock(true);
      }
      focusItem({ uid: from, lat: sender.lat, lon: sender.lon });
      const on = list.querySelector(".crow.on");
      if (on) on.scrollIntoView({ block: "nearest" });
    };
    const groupsFor = () => {
      const groups = new Map();
      const needle = filter.toLowerCase();
      const add = (name, it) => {
        if (needle && ![it.title, it.uid, it.team, it.role, it.soft].join(" ").toLowerCase().includes(needle)) return;
        if (!groups.has(name)) groups.set(name, []);
        groups.get(name).push(it);
      };
      const alerts = alertsBySender();
      const raised = (it) => {
        const a = it.uid && alerts.get(it.uid);
        if (a) Object.assign(it, { alert: true, sub: [alertName(a.type), fmtAgo(a.time)] });
        return it;
      };
      if (dockTab === "contacts") {
        const seen = new Set();
        for (const c of clients) {
          if (c.internal) continue;
          const info = c.info || {};
          if (c.kind === "peer" || c.kind === "federation") {
            add("Server links", {
              title: c.name || c.remote,
              sub: [c.kind === "federation" ? "Federation" : "Server link", c.remote],
              live: true,
            });
            continue;
          }
          if (info.uid) seen.add(info.uid);
          const v = info.uid && S.events.get(info.uid);
          const p = posOf(v) || (info.lat || info.lon ? [info.lat, info.lon] : null);
          const name = info.callsign || c.name || c.user || c.remote;
          add(
            c.kind === "mesh" || c.kind === "meshtastic"
              ? "Mesh radios"
              : c.kind === "api" || c.kind === "websocket"
                ? "Web and API"
                : "TAK devices",
            raised({
              uid: info.uid,
              title: name,
              team: info.team || (v && v.team),
              role: info.role,
              soft: [info.platform, info.version, c.user].filter(Boolean).join(" "),
              sub:
                info.role || info.team
                  ? [info.role]
                  : [[info.platform, info.version].filter(Boolean).join(" ") || c.user || c.kind],
              battery: info.battery,
              lat: p ? p[0] : 0,
              lon: p ? p[1] : 0,
              chat: info.callsign || "",
              live: true,
            }),
          );
        }
        for (const v of S.events.values()) {
          if (!isLive(v) || seen.has(v.uid) || v.shape || !(v.type || "").startsWith("a-")) continue;
          if (v.lat === 0 && v.lon === 0) continue;
          add(
            "Other tracks",
            raised({
              uid: v.uid,
              title: v.callsign || v.uid,
              team: v.team,
              sub: [AFF[SlippyMap.affiliation(v.type)] || "Track"],
              lat: v.lat,
              lon: v.lon,
              live: true,
            }),
          );
        }
        if (scope === "all" && devices) {
          for (const d of devices) {
            if (seen.has(d.uid)) continue;
            add(
              "Offline",
              raised({
                uid: d.uid,
                title: d.callsign || d.uid,
                soft: [d.platform, d.version, d.user].filter(Boolean).join(" "),
                sub: [h("span", null, "Last seen ", fmtAgo(d.lastSeen))],
                lat: d.lat,
                lon: d.lon,
                live: false,
              }),
            );
          }
        }
      } else {
        for (const v of S.events.values()) {
          const t = v.type || "";
          if (!isLive(v) || t.startsWith("t-") || t.startsWith("b-t-f") || t === "b-a-o-can") continue;
          if (t.startsWith("a-") && !v.shape) continue;
          const p = posOf(v);
          if (!p) continue;
          let kind = v.shape ? "Shapes and routes" : "Points";
          if (t.startsWith("b-a-")) kind = "Alerts";
          const rows = kind === "Shapes and routes" ? shapeRows(v) : [];
          const from = kind === "Alerts" ? alertSender(v) : "";
          const fromName = from ? senderName(from) : "";
          add(kind, {
            uid: v.uid,
            title: v.callsign || v.uid,
            team: v.team,
            sub:
              kind === "Alerts"
                ? [alertName(t), fromName && h("span", null, "Sent by ", fromName), fmtAgo(v.time)]
                : rows.length
                  ? [rows[0][1], rows[2] && rows[2][1]]
                  : [v.remarks || t],
            lat: p[0],
            lon: p[1],
            alert: kind === "Alerts",
            from: fromName ? v : null,
            live: true,
          });
        }
      }
      const order = [
        "Alerts",
        "TAK devices",
        "Mesh radios",
        "Web and API",
        "Other tracks",
        "Server links",
        "Points",
        "Shapes and routes",
        "Offline",
      ];
      return [...groups.entries()].sort((a, b) => order.indexOf(a[0]) - order.indexOf(b[0]));
    };
    const row = (it) => {
      const canGo = !!(it.uid && S.events.get(it.uid)) || !!(it.lat || it.lon);
      const cls =
        "crow" +
        (it.live ? "" : " off") +
        (it.alert ? " alert" : "") +
        (it.uid && it.uid === map.selected ? " on" : "");
      const sub = h(
        "small",
        null,
        it.team
          ? h("span", { class: "team" }, h("i", { class: "sw", style: "background:" + teamColor(it.team) }), it.team)
          : null,
        ...it.sub.filter((x) => x !== "" && x != null).map((x) => h("span", null, x)),
      );
      const lead = it.alert ? h("span", { class: "lead alert" }, icon("alert", 16)) : null;
      const main = canGo
        ? h(
            "button",
            { type: "button", class: "cmain", title: "Show on map", onclick: () => focusItem(it) },
            h("b", null, it.title),
            sub,
          )
        : h("div", { class: "cmain" }, h("b", null, it.title), sub);
      const bat = Number(it.battery);
      return h(
        "div",
        { class: cls, style: it.team ? "--team:" + teamColor(it.team) : null },
        lead,
        main,
        it.battery
          ? h(
              "span",
              { class: "bat" + (bat && bat <= LOW_BATTERY_PERCENT ? " low" : ""), title: "Battery" },
              icon("battery", 14),
              it.battery + "%",
            )
          : null,
        it.chat
          ? h(
              "a",
              {
                class: "button icon-only ghost small",
                href: "#/chat/" + enc(it.chat),
                title: "Message",
                "aria-label": "Message " + it.title,
              },
              icon("chat", 15),
            )
          : null,
        it.from
          ? h(
              "button",
              {
                type: "button",
                class: "icon-only ghost small",
                title: "Show the sender in Contacts",
                "aria-label": "Show the sender of " + it.title + " in Contacts",
                onclick: () => focusAlert(it.from),
              },
              icon("contacts", 15),
            )
          : null,
      );
    };
    function renderDock() {
      clearTimeout(renderTimer);
      renderTimer = null;
      if (!dockOpen) return;
      panel.dataset.tab = dockTab;
      for (const b of [tabC, tabM]) b.setAttribute("aria-selected", String(b.dataset.tab === dockTab));
      for (const b of seg.children) b.setAttribute("aria-pressed", String(b.dataset.scope === scope));
      seg.hidden = dockTab !== "contacts";
      const groups = groupsFor();
      const total = groups.reduce((n, [name, items]) => n + (name === "Offline" ? 0 : items.length), 0);
      const other = dockTab === "contacts" ? tabM : tabC;
      (dockTab === "contacts" ? tabC : tabM).querySelector(".n").textContent = String(total);
      other.querySelector(".n").textContent = "";
      const keepScroll = list.scrollTop;
      clear(list);
      if (!groups.length) {
        list.append(
          h(
            "div",
            { class: "dock-empty" },
            filter
              ? h("span", null, 'Nothing matches "' + filter + '".')
              : dockTab === "contacts"
                ? h("span", null, "No devices are connected. ", h("a", { href: "#/connect" }, "Connect a device"), ".")
                : h("span", null, "No markers, shapes or alerts on the map."),
          ),
        );
        return;
      }
      for (const [name, items] of groups) {
        items.sort((a, b) => (b.alert ? 1 : 0) - (a.alert ? 1 : 0) || String(a.title).localeCompare(String(b.title)));
        const closed = collapsed.has(name) && !filter && !items.some((it) => it.uid && it.uid === map.selected);
        list.append(
          h(
            "button",
            {
              type: "button",
              class: "ghead" + (name === "Alerts" ? " alert" : ""),
              "aria-expanded": String(!closed),
              onclick: () => {
                if (collapsed.has(name)) collapsed.delete(name);
                else collapsed.add(name);
                store("dock-collapsed", [...collapsed].join("|"));
                renderDock();
              },
            },
            icon("chevron", 14),
            h("span", { class: "gt" }, name),
            h("span", { class: "gn" }, String(items.length)),
          ),
        );
        if (!closed) for (const it of items) list.append(row(it));
      }
      list.scrollTop = keepScroll;
    }
    const soon = () => {
      if (dockOpen && !renderTimer) renderTimer = setTimeout(renderDock, DOCK_REDRAW_MS);
    };
    const loadClients = async () => {
      if (!dockOpen || document.hidden) return;
      try {
        clients = await api("GET", "/api/clients");
        renderDock();
      } catch (e) {
        console.warn("could not load the connected clients", e);
      }
    };
    const loadDevices = async () => {
      try {
        devices = await api("GET", "/api/devices");
        renderDock();
      } catch (e) {
        console.warn("could not load the devices", e);
      }
    };
    const setDock = (open) => {
      dockOpen = open;
      if (window.innerWidth >= WIDE_SCREEN_PX) store("dock", open ? "1" : "0");
      onDock(open);
      if (open) {
        loadClients();
        if (scope === "all") loadDevices();
        renderDock();
      }
    };

    const keep = (v) => {
      redraw();
      if (!fitted && S.events.size) fitAll();
      if (map.selected && v && v.uid === map.selected) showInfo({ uid: v.uid, v: v });
      soon();
    };
    S.keep.add(keep);
    let tick = 0;
    const timer = setInterval(() => {
      tick++;
      redraw();
      if (showTracks && tick % 3 === 0) loadTracks();
      loadClients();
      if (scope === "all" && dockOpen && !document.hidden) loadDevices();
    }, PAGE_REFRESH_MS);
    S.stopOps = () => {
      clearInterval(timer);
      S.keep.delete(keep);
      mapTopWatch.disconnect();
      map.destroy();
    };
    refreshEvents().then(() => {
      redraw();
      fitAll();
      showPos(map.lat, map.lon);
    });
    showPos(map.lat, map.lon);
    setTimeout(() => setDock(dockOpen), 0);

    return {
      stage: stage,
      panel: panel,
      map: map,
      dock: setDock,
      tools: h("div", { class: "tabwrap" }, baseBtn),
      restyle: () => map.setStyle(...mapLook()),
      focusAlert: focusAlert,
      shown: () => {
        map.resize();
        redraw();
      },
    };
  }

  function markPluginNav() {
    const cur = S.page === "plugin" ? decodeURIComponent(location.hash.split("/")[2] || "") : "";
    for (const a of document.querySelectorAll(".side nav a[data-plugin]")) {
      const on = a.dataset.plugin === cur;
      a.classList.toggle("active", on);
      if (on) a.setAttribute("aria-current", "page");
      else a.removeAttribute("aria-current");
    }
  }

  async function pagePluginView(main, params) {
    const name = params[0] || "";
    const info =
      (S.pluginPages || []).find((p) => p.name === name) ||
      (await api("GET", "/api/plugin-pages")).find((p) => p.name === name);
    if (!info) {
      main.append(h("div", { class: "notice" }, "That plugin page is not available."));
      return;
    }
    showPageTitle(info.page);
    pageHead(
      main,
      info.page,
      info.description || "",
      h("a", { class: "button", href: info.url, target: "_blank", rel: "noopener" }, "Open in a new tab"),
    );
    main.append(h("iframe", { class: "plugin-frame", src: info.url, title: info.page }));
    markPluginNav();
  }

  async function route() {
    if (!S.me) return;
    const hash = location.hash.replace(/^#\/?/, "");
    const [id, ...rest] = hash.split("/");
    let page = PAGES.find((p) => p.id && p.id === id && (!p.admin || S.me.admin));
    if (!page) {
      page = PAGES.find((p) => p.id);
      if (id) {
        location.replace("#/" + page.id);
        return;
      }
    }
    if (S.cleanup) {
      try {
        S.cleanup();
      } catch (e) {
        console.error("page cleanup failed", e);
      }
      S.cleanup = null;
    }
    S.listeners.clear();
    for (const close of Array.from(S.modals)) close();
    if (!document.getElementById("main")) layout();
    if (S.closeSide) S.closeSide();
    for (const a of document.querySelectorAll(".side nav a:not([data-plugin])")) {
      a.classList.toggle("active", a.dataset.page === page.id);
      if (a.dataset.page === page.id) a.setAttribute("aria-current", "page");
      else a.removeAttribute("aria-current");
    }
    const main = clear(document.getElementById("main"));
    if (S.page !== page.id) window.scrollTo(0, 0);
    S.page = page.id;
    markTabs();
    showPageTitle(page.title);
    try {
      const c = await page.render(main, rest.map(decodeURIComponent));
      if (typeof c === "function") S.cleanup = c;
    } catch (e) {
      main.append(h("div", { class: "notice" }, "Could not load this page: " + e.message));
    }
  }

  function stopOps() {
    if (S.stopOps) S.stopOps();
    S.stopOps = null;
    OPS = null;
  }

  function showLogin(message) {
    disconnectStream();
    stopCalls();
    stopOps();
    clearInterval(countTimer);
    S.me = null;
    S.csrf = "";
    if (S.cleanup) {
      try {
        S.cleanup();
      } catch (e) {
        console.error("page cleanup failed", e);
      }
      S.cleanup = null;
    }
    clear(root);
    const err = h("div", { class: "err", role: "alert" }, message || "");
    const form = h(
      "form",
      { class: "login", autocomplete: "on" },
      mark(MARK_SIZE_PX.signIn),
      h("h1", null, "Sign in to GolangTAKServer"),
      h("p", { class: "lead" }, "Manage devices, users and links on this server."),
      h("label", { for: "u" }, "User name"),
      h("input", {
        id: "u",
        name: "username",
        autocomplete: "username",
        required: true,
        autocapitalize: "none",
        spellcheck: "false",
      }),
      h("label", { for: "p" }, "Password"),
      h("input", { id: "p", name: "password", type: "password", autocomplete: "current-password", required: true }),
      h("button", { type: "submit", class: "primary" }, "Sign in"),
      err,
    );
    form.addEventListener("submit", async (ev) => {
      ev.preventDefault();
      err.textContent = TR("");
      try {
        const r = await api("POST", "/api/login", {
          username: form.querySelector("#u").value.trim(),
          password: form.querySelector("#p").value,
        });
        if (r.twoFactor) return showCodeStep(r);
        S.csrf = r.csrf;
        await boot();
      } catch (e) {
        err.textContent = TR(e.status === HTTP_UNAUTHORIZED ? "Wrong user name or password." : e.message);
      }
    });
    const links = h("div", { class: "login-links" });
    form.append(
      links,
      h(
        "div",
        { class: "foot" },
        "GolangTAKServer is open source and not affiliated with tak.gov or the TAK Product Center.",
        h(
          "div",
          { class: "login-lang" },
          h("span", { class: "lang-field" }, icon("globe", 18), langSelect("loginlang")),
        ),
      ),
    );
    root.append(h("div", { class: "login-wrap" }, form));
    form.querySelector("#u").focus();
    api("GET", "/api/auth/options")
      .then((o) => {
        if (o.sso)
          links.append(
            h("a", { href: "/login/auth?next=" + encodeURIComponent("/" + location.hash) }, "Sign in with " + o.sso),
          );
        if (o.passwordReset)
          links.append(
            h("a", { href: "#", onclick: (ev) => (ev.preventDefault(), authScreen("forgot")) }, "Forgot password?"),
          );
        if (o.registration)
          links.append(
            h("a", { href: "#", onclick: (ev) => (ev.preventDefault(), authScreen("register")) }, "Create an account"),
          );
      })
      .catch(() => {});
  }

  function showCodeStep(ch) {
    clear(root);
    const err = h("div", { class: "err", role: "alert" });
    const form = h(
      "form",
      { class: "login" },
      mark(MARK_SIZE_PX.signIn),
      h("h1", null, "Enter your code"),
      h(
        "p",
        { class: "lead" },
        ch.twoFactor === "email"
          ? "We emailed you a 6-digit code."
          : "Open your authenticator app and enter the 6-digit code for this server.",
        " You can also use a recovery code.",
      ),
      h("label", { for: "code" }, "Code"),
      h("input", {
        id: "code",
        inputmode: "numeric",
        autocomplete: "one-time-code",
        required: true,
        autocapitalize: "none",
        spellcheck: "false",
      }),
      h("button", { type: "submit", class: "primary" }, "Verify"),
      h(
        "div",
        { class: "login-links" },
        h("a", { href: "#", onclick: (ev) => (ev.preventDefault(), showLogin()) }, "Back"),
      ),
      err,
    );
    form.addEventListener("submit", async (ev) => {
      ev.preventDefault();
      err.textContent = TR("");
      try {
        const r = await api("POST", "/api/login/verify", {
          challenge: ch.challenge,
          code: form.querySelector("#code").value,
        });
        S.csrf = r.csrf;
        location.hash = "#/overview";
        await boot();
      } catch (e) {
        err.textContent = TR(e.message);
      }
    });
    root.append(h("div", { class: "login-wrap" }, form));
    form.querySelector("#code").focus();
  }

  function authScreen(kind, token) {
    clear(root);
    const err = h("div", { class: "err", role: "alert" });
    const done = h("div", { class: "ok-msg", role: "status" });
    const fields = {
      forgot: [
        "Reset your password",
        "Enter your user name or email address. If the account has an email address, a reset link is sent to it.",
        [["login", "User name or email", "text", "username"]],
        "Send reset link",
      ],
      register: [
        "Create an account",
        "Your account becomes active after you confirm your email address.",
        [
          ["username", "User name", "text", "username"],
          ["email", "Email", "email", "email"],
          ["password", "Password", "password", "new-password"],
        ],
        "Create account",
      ],
      reset: [
        "Choose a new password",
        "Use at least 8 characters.",
        [
          ["password", "New password", "password", "new-password"],
          ["password2", "Repeat new password", "password", "new-password"],
        ],
        "Save password",
      ],
      verify: ["Confirming your email", "", [], ""],
    }[kind];
    const form = h(
      "form",
      { class: "login" },
      mark(MARK_SIZE_PX.signIn),
      h("h1", null, fields[0]),
      fields[1] ? h("p", { class: "lead" }, fields[1]) : null,
    );
    for (const [id, label, type, ac] of fields[2])
      form.append(
        h("label", { for: id }, label),
        h("input", {
          id: id,
          type: type,
          autocomplete: ac,
          required: true,
          autocapitalize: "none",
          spellcheck: "false",
          minlength: type === "password" ? 8 : null,
        }),
      );
    if (kind === "register")
      form.append(
        h("label", { for: "regtoken" }, "Registration code"),
        h("input", {
          id: "regtoken",
          type: "text",
          autocomplete: "off",
          autocapitalize: "none",
          spellcheck: "false",
          placeholder: "only if you were given one",
        }),
      );
    if (fields[3]) form.append(h("button", { type: "submit", class: "primary" }, fields[3]));
    form.append(
      done,
      err,
      h(
        "div",
        { class: "login-links" },
        h(
          "a",
          { href: "#", onclick: (ev) => (ev.preventDefault(), (location.hash = ""), showLogin()) },
          "Back to sign in",
        ),
      ),
    );
    const v = (id) => form.querySelector("#" + id).value;
    const submit = async () => {
      err.textContent = done.textContent = TR("");
      try {
        let r;
        if (kind === "forgot") r = await api("POST", "/api/password/forgot", { login: v("login").trim() });
        if (kind === "register")
          r = await api("POST", "/api/register", {
            username: v("username").trim(),
            email: v("email").trim(),
            password: v("password"),
            token: v("regtoken").trim(),
          });
        if (kind === "reset") {
          if (v("password") !== v("password2")) throw new Error("The passwords do not match.");
          await api("POST", "/api/password/reset", { token: token, password: v("password") });
          r = { message: "Password changed. Sign in with it now." };
        }
        if (kind === "verify") r = await api("POST", "/api/register/verify", { token: token });
        done.textContent = TR(r.message);
        for (const el of form.querySelectorAll("input,button[type=submit]")) el.disabled = true;
      } catch (e) {
        err.textContent = TR(e.message);
      }
    };
    form.addEventListener("submit", (ev) => (ev.preventDefault(), submit()));
    root.append(h("div", { class: "login-wrap" }, form));
    if (kind === "verify") submit();
    const first = form.querySelector("input");
    if (first) first.focus();
  }

  async function signOut() {
    try {
      await api("POST", "/api/logout");
    } catch (e) {
      // Signing out still clears this page when the server cannot be reached.
    }
    showLogin("Signed out.");
  }

  async function boot() {
    theme();
    await loadLang();
    const link = /^#\/(reset|verify)\/([A-Za-z0-9_-]+)$/.exec(location.hash);
    if (link && !S.me) {
      history.replaceState(null, "", location.pathname);
      return authScreen(link[1], link[2]);
    }
    try {
      S.me = await api("GET", "/api/me");
    } catch (e) {
      if (!S.me) showLogin(e.message === "Please sign in again." ? "" : e.message);
      return;
    }
    S.csrf = S.me.csrf || S.csrf;
    layout();
    connectStream();
    connectCalls();
    await route();
  }

  function panel(title, meta, ...body) {
    const flush =
      body.length === 1 &&
      body[0] &&
      body[0].classList &&
      (body[0].classList.contains("table-wrap") || body[0].classList.contains("empty"));
    return h(
      "section",
      { class: "panel" },
      h("header", null, h("h2", null, title), meta || null),
      h("div", { class: "pb" + (flush ? " flush" : "") }, body),
    );
  }

  function pill(state, text) {
    const s = String(state || "").toLowerCase();
    let cls = "";
    if (/^(connected|running|listening|online|ok|healthy|enabled)/.test(s)) cls = "ok";
    else if (/(connecting|starting|waiting|reconnect|retry|idle)/.test(s)) cls = "warn";
    else if (/(problem|error|fail|refused|down|stopped|disconnected|denied)/.test(s)) cls = "bad";
    return h("span", { class: "pill " + cls }, text || state || "unknown");
  }

  function fmtPct(v) {
    return (Number(v) || 0).toFixed(Number(v) >= 10 ? 0 : 1) + "%";
  }

  function fmtRate(v, unit) {
    v = Number(v) || 0;
    if (unit === "B") return fmtBytes(v) + "/s";
    return (v >= 100 ? Math.round(v) : v.toFixed(1)) + " " + unit + "/s";
  }

  function level(pct) {
    if (pct >= METER_BAD_PERCENT) return "bad";
    return pct >= METER_WARN_PERCENT ? "warn" : "";
  }

  function meter(label, used, total, detail) {
    const pct = total > 0 ? Math.min(100, (used / total) * 100) : 0;
    const lv = level(pct);
    const levelLabel = lv === "bad" ? "  Critical" : "  High";
    return h(
      "div",
      {
        class: "meter " + lv,
        role: "meter",
        "aria-label": label,
        "aria-valuemin": "0",
        "aria-valuemax": "100",
        "aria-valuenow": pct.toFixed(0),
      },
      h(
        "div",
        { class: "row" },
        h("span", null, label, lv ? h("span", { class: "state" }, levelLabel) : null),
        h("span", null, fmtPct(pct)),
      ),
      h("div", { class: "track" }, h("div", { class: "fill", style: "width:" + pct.toFixed(1) + "%" })),
      h("div", { class: "row small" }, h("span", { class: "muted" }, detail || ""), h("span", null, "")),
    );
  }

  function lineChart(points, opts) {
    const ns = "http://www.w3.org/2000/svg";
    const el = (tag, attrs) => {
      const e = document.createElementNS(ns, tag);
      for (const [k, v] of Object.entries(attrs || {})) e.setAttribute(k, String(v));
      return e;
    };
    const wrap = h("div", { class: "chart" });
    const tip = h("div", { class: "tip" });
    let lastW = 0;
    const build = () => {
      const W = Math.max(CHART_WIDTH_PX.min, Math.round(wrap.clientWidth || CHART_WIDTH_PX.fallback)),
        H = 170,
        L = 44,
        R = 70,
        T = 8,
        B = 22;
      if (W === lastW) return;
      lastW = W;
      const svg = el("svg", {
        viewBox: "0 0 " + W + " " + H,
        width: W,
        height: H,
        role: "img",
        "aria-label": TR(opts.label),
      });
      const vals = points.map((p) => p.v);
      let max = opts.max || Math.max(1, ...vals) * CHART_HEADROOM;
      const step = opts.bytes ? byteStep(max / 4) : niceStep(max / 4);
      max = Math.max(step * 4, opts.max || 0);
      const x = (i) => L + (points.length > 1 ? (i / (points.length - 1)) * (W - L - R) : 0);
      const y = (v) => T + (1 - v / max) * (H - T - B);
      for (let k = 0; k <= 4; k++) {
        const v = (max / 4) * k;
        svg.append(el("line", { class: "gl", x1: L, x2: W - R, y1: y(v), y2: y(v) }));
        const t = el("text", { class: "tick", x: L - 8, y: y(v) + 4, "text-anchor": "end" });
        t.textContent = opts.fmtAxis(v);
        svg.append(t);
      }
      if (points.length > 1) {
        const secs = Math.round((points[points.length - 1].t - points[0].t) / 1000);
        const t0 = el("text", { class: "tick", x: L, y: H - 4 });
        t0.textContent = TR(secs < SHOW_SECONDS_UNTIL ? secs + " s ago" : Math.round(secs / 60) + " min ago");
        const t1 = el("text", { class: "tick", x: W - R, y: H - 4, "text-anchor": "end" });
        t1.textContent = TR("now");
        svg.append(t0, t1);
        const d = points.map((p, i) => (i ? "L" : "M") + x(i).toFixed(1) + " " + y(p.v).toFixed(1)).join(" ");
        svg.append(
          el("path", {
            class: "area",
            d: d + " L" + x(points.length - 1).toFixed(1) + " " + y(0) + " L" + x(0) + " " + y(0) + " Z",
          }),
        );
        svg.append(el("path", { class: "line", d: d }));
        const last = points[points.length - 1];
        const lab = el("text", {
          class: "tick",
          x: x(points.length - 1) + 10,
          y: y(last.v) + 4,
          style: "fill:var(--text);font-weight:600",
        });
        lab.textContent = opts.fmt(last.v);
        svg.append(lab);
      }
      const xh = el("line", { class: "xh", y1: T, y2: H - B, style: "display:none" });
      const dot = el("rect", { class: "end", width: 8, height: 8, style: "display:none" });
      svg.append(xh, dot);
      const hit = el("rect", { class: "hit", x: L, y: T, width: W - L - R, height: H - T - B, tabindex: "0" });
      svg.append(hit);
      const show = (i) => {
        if (i < 0 || i >= points.length) return;
        const p = points[i];
        const px = x(i),
          py = y(p.v);
        xh.setAttribute("x1", px);
        xh.setAttribute("x2", px);
        xh.style.display = "";
        dot.setAttribute("x", px - 4);
        dot.setAttribute("y", py - 4);
        dot.style.display = "";
        clear(tip).append(h("b", null, opts.fmt(p.v)), h("span", null, fmtTime(p.t).slice(TIME_OF_DAY_INDEX)));
        tip.style.left = px.toFixed(0) + "px";
        tip.style.top = (py - TIP_OFFSET_PX).toFixed(0) + "px";
        tip.style.display = "block";
      };
      const hide = () => {
        xh.style.display = dot.style.display = "none";
        tip.style.display = "none";
      };
      let cur = points.length - 1;
      hit.addEventListener("pointermove", (ev) => {
        const r = svg.getBoundingClientRect();
        const vx = ev.clientX - r.left;
        cur = Math.round(((vx - L) / (W - L - R)) * (points.length - 1));
        show(Math.max(0, Math.min(points.length - 1, cur)));
      });
      hit.addEventListener("pointerleave", hide);
      hit.addEventListener("focus", () => show((cur = points.length - 1)));
      hit.addEventListener("blur", hide);
      hit.addEventListener("keydown", (ev) => {
        if (ev.key === "ArrowLeft" || ev.key === "ArrowRight") {
          ev.preventDefault();
          cur = Math.max(0, Math.min(points.length - 1, cur + (ev.key === "ArrowLeft" ? -1 : 1)));
          show(cur);
        }
      });
      clear(wrap).append(svg, tip);
    };
    requestAnimationFrame(build);
    if (window.ResizeObserver) {
      const ro = new ResizeObserver(() => build());
      ro.observe(wrap);
    }
    return wrap;
  }

  function byteStep(raw) {
    let u = 1;
    while (raw / u >= 1024) u *= 1024;
    return niceStep(raw / u) * u;
  }

  function niceStep(raw) {
    if (!(raw > 0)) return 1;
    const p = Math.pow(10, Math.floor(Math.log10(raw)));
    const n = raw / p;
    const step = [1, 2, 2.5, 5].find((s) => n <= s) || 10;
    return step * p;
  }

  function perfMeters(pf) {
    const sys = pf.system || {},
      cur = pf.current || {};
    const out = [];
    if (pf.process && pf.process.cpuMeasured)
      out.push(meter("Server process CPU", cur.cpu || 0, 100, "of " + sys.cpus + " CPU cores"));
    if (sys.cpuMeasured) out.push(meter("System CPU", cur.systemCpu || 0, 100, "all processes"));
    if (sys.memoryTotal && sys.memoryAvailable !== undefined)
      out.push(
        meter(
          "System memory",
          sys.memoryTotal - sys.memoryAvailable,
          sys.memoryTotal,
          fmtBytes(sys.memoryTotal - sys.memoryAvailable) + " of " + fmtBytes(sys.memoryTotal),
        ),
      );
    else if (sys.memoryTotal)
      out.push(
        meter(
          "Server process memory",
          pf.process.memory,
          sys.memoryTotal,
          fmtBytes(pf.process.memory) + " of " + fmtBytes(sys.memoryTotal),
        ),
      );
    if (sys.disk)
      out.push(
        meter(
          "Disk",
          sys.disk.total - sys.disk.free,
          sys.disk.total,
          fmtBytes(sys.disk.free) + " free of " + fmtBytes(sys.disk.total),
        ),
      );
    return out;
  }

  async function pageOverview(main) {
    const [st, em, clients, pf] = await Promise.all([
      api("GET", "/api/status"),
      api("GET", "/api/emergencies").catch(() => []),
      api("GET", "/api/clients").catch(() => []),
      S.me.admin ? api("GET", "/api/performance").catch(() => null) : null,
    ]);
    const online = clients.filter(isDevice);
    pageHead(
      main,
      "Overview",
      "Running. Up " + TR(fmtDuration(st.uptimeSeconds)) + ", version " + st.version + ".",
      btn("Open map", go("#/map"), "", "map"),
      btn("Connect a device", go("#/connect"), "primary", "connect"),
    );

    if (S.me.admin) {
      const loopback = !st.address || /^(127\.|localhost$|::1$)/.test(st.address);
      const steps = [
        {
          done: !S.me.initialPassword,
          what: "Change the generated administrator password",
          hash: "#/account",
          action: "Change password",
        },
        {
          done: !loopback,
          what: "Set the address devices use to reach this server (now " + (st.address || "not set") + ")",
          hash: "#/settings/general",
          action: "Set address",
        },
        { done: st.users > 1, what: "Add a user for each person or team", hash: "#/users", action: "Add users" },
        { done: st.devices > 0, what: "Connect the first device", hash: "#/connect", action: "Connect a device" },
      ];
      const done = steps.filter((s) => s.done).length;
      if (done < steps.length) {
        main.append(
          h(
            "div",
            { class: "checklist" },
            h(
              "div",
              { class: "head" },
              h("b", null, "Finish setting up"),
              h(
                "span",
                { class: "meter" },
                h("span", { class: "bar" }, h("span", { style: "width:" + (done / steps.length) * 100 + "%" })),
                done + " of " + steps.length + " done",
              ),
            ),
            h(
              "ol",
              null,
              steps.map((s) =>
                h(
                  "li",
                  { class: s.done ? "done" : "" },
                  h("span", { class: "box", "aria-hidden": "true" }, s.done ? icon("check", 13) : null),
                  h("span", { class: "what" }, s.what, h("span", { class: "sr" }, s.done ? " (done)" : " (to do)")),
                  s.done ? null : h("a", { class: "button small", href: s.hash }, s.action),
                ),
              ),
            ),
          ),
        );
      }
    }

    const stat = (n, label, hash, ic, sub, bad) =>
      h(
        hash ? "a" : "div",
        { class: "stat" + (bad ? " bad" : ""), href: hash || undefined },
        h("div", { class: "sh" }, h("span", null, label), icon(ic, 16)),
        h("div", { class: "n" }, n),
        sub ? h("div", { class: "sub" }, sub) : null,
      );
    const cur = pf && pf.current;
    main.append(
      h(
        "div",
        { class: "stats" },
        stat(online.length, "Online now", "#/clients", "online", st.devices + " devices seen in total"),
        stat(em.length, "Emergencies", "#/map", "alert", em.length ? "Active now" : "None active", em.length > 0),
        stat(st.missions, "Missions", "#/missions", "missions", st.files + " shared files"),
        cur
          ? stat(fmtPct(cur.cpu), "Server CPU", "#/performance", "cpu", fmtRate(cur.messages, "msg"))
          : stat(st.users, "Users", S.me.admin ? "#/users" : null, "users"),
        cur
          ? stat(
              fmtBytes(cur.memory),
              "Server memory",
              "#/performance",
              "memory",
              pf.system.memoryTotal ? "of " + fmtBytes(pf.system.memoryTotal) + " installed" : "in use",
            )
          : null,
      ),
    );

    online.sort((a, b) => new Date(b.lastSeen) - new Date(a.lastSeen));
    const name = (c) => (c.info && c.info.callsign) || c.name || c.remote;
    main.append(
      h(
        "div",
        { class: "cols" },
        panel(
          "Online now",
          h("a", { class: "meta", href: "#/clients" }, online.length > 8 ? "View all " + online.length : "View list"),
          table(
            [
              { title: "Callsign", cls: "nowrap", render: (r) => h("b", null, name(r)) },
              {
                title: "Software",
                render: (r) => (r.info ? [r.info.platform, r.info.version].filter(Boolean).join(" ") : "") || r.kind,
              },
              { title: "Battery", cls: "num", render: (r) => (r.info && r.info.battery ? r.info.battery + "%" : "-") },
              { title: "Last seen", cls: "nowrap", render: (r) => fmtAgo(r.lastSeen) },
            ],
            online.slice(0, 8),
            h(
              "span",
              null,
              "No devices are connected. ",
              h("a", { href: "#/connect" }, "Connect a device"),
              " to get started.",
            ),
            () => (location.hash = "#/clients"),
          ),
        ),
        panel(
          "Active emergencies",
          em.length ? pill("problem", em.length + " active") : pill("ok", "All clear"),
          table(
            [
              { title: "Callsign", render: (r) => h("b", null, r.callsign || "-") },
              { title: "Alert", render: (r) => alertName(r.type) },
              { title: "Position", render: (r) => h("span", { class: "mono small" }, fmtCoord(r.lat, r.lon)) },
              { title: "Since", cls: "nowrap", render: (r) => fmtAgo(r.time) },
            ],
            em,
            "No active emergencies.",
            () => (location.hash = "#/map"),
          ),
        ),
      ),
    );

    const links = [];
    for (const p of st.peers || [])
      links.push({ name: p.name, kind: "Server link", state: p.state, detail: p.error || p.url, hash: "#/links" });
    if (st.federation && st.federation.enabled)
      links.push({
        name: "Federation",
        kind: "TAK Server federation",
        state: "listening",
        detail: [
          (st.ports || {}).federation ? "v1 port " + st.ports.federation : "",
          (st.ports || {}).federationV2 ? "v2 port " + st.ports.federationV2 : "",
        ]
          .filter(Boolean)
          .map(TR)
          .join(", "),
        hash: "#/links",
      });
    const mesh = st.meshtastic || {};
    if (mesh.enabled) {
      const problem = mesh.brokerError || mesh.upstreamError;
      links.push({
        name: "Meshtastic",
        kind: "LoRa mesh",
        state: problem ? "problem" : "running",
        detail:
          problem ||
          (mesh.nodes || []).length + " nodes heard, " + mesh.packetsIn + " packets in, " + mesh.packetsOut + " out",
        hash: "#/settings/meshtastic",
      });
    }
    for (const f of (st.feeds || []).filter((x) => x.enabled))
      links.push({
        name: f.name === "adsb" ? "ADS-B aircraft" : "AIS ships",
        kind: "Data feed",
        state: f.error ? "problem" : "running",
        detail: f.error || f.items + " items, updated " + TR(fmtAgo(f.lastOk)),
        hash: "#/settings/feeds",
      });

    const right = pf
      ? panel(
          "Server load",
          h("a", { class: "meta", href: "#/performance" }, "Details"),
          h("div", { class: "meters" }, perfMeters(pf)),
        )
      : panel(
          "Server",
          null,
          kv([
            ["Host", st.hostname],
            ["System", st.os + "/" + st.arch],
            ["Started", fmtTime(st.started)],
          ]),
        );
    main.append(
      h(
        "div",
        { class: "cols" },
        panel(
          "Links and integrations",
          S.me.admin ? h("a", { class: "meta", href: "#/links" }, "Manage") : null,
          table(
            [
              { title: "Name", cls: "nowrap", render: (r) => h("b", null, r.name) },
              { title: "Kind", cls: "nowrap", key: "kind" },
              { title: "State", cls: "nowrap", render: (r) => pill(r.state) },
              { title: "Detail", render: (r) => h("span", { class: "small muted" }, r.detail || "-") },
            ],
            links,
            S.me.admin
              ? h(
                  "span",
                  null,
                  "Nothing linked yet. Connect other servers under ",
                  h("a", { href: "#/links" }, "Server links"),
                  ", or turn on ",
                  h("a", { href: "#/settings/meshtastic" }, "Meshtastic"),
                  " and ",
                  h("a", { href: "#/settings/feeds" }, "data feeds"),
                  ".",
                )
              : "No links to other servers.",
            S.me.admin ? (r) => (location.hash = r.hash) : null,
          ),
        ),
        right,
      ),
    );

    const p = st.ports || {};
    const portRows = [
      ["TAK SSL (TLS)", p.tls, "ATAK, WinTAK, iTAK, TAK Aware with certificates"],
      ["TAK TCP", p.tcp, st.allowAnonymous ? "Unencrypted, no sign-in" : "Disabled for unsigned clients"],
      ["TAK TCP (second port)", p.tcpAlt, "Unencrypted"],
      ["UDP", p.udp, "Unencrypted datagrams"],
      ["Certificate enrollment", p.enroll, "HTTPS, sign in with user name and password"],
      ["Web and API (HTTPS)", p.https, "Marti API with client certificates"],
      ["Web and API (HTTP)", p.http, "Marti API and this dashboard"],
      ["WebSocket CoT", p.websocket, "Browser and TAK-compatible software"],
      ["FreeTAKServer API", p.api, "REST API compatible with FreeTAKServer"],
      ["Federation v1", st.federation && st.federation.enabled ? p.federation : 0, "TAK Server federation"],
      ["Federation v2", st.federation && st.federation.enabled ? p.federationV2 : 0, "TAK Server federation (gRPC)"],
      ["Meshtastic MQTT", mesh.enabled ? mesh.brokerPort : 0, "Meshtastic gateway nodes"],
    ].filter((r) => r[1] > 0);
    const kinds = Object.entries(st.clientsByKind || {})
      .map(([k, v]) => k + " " + v)
      .join(", ");
    const more = (title, ...body) =>
      h("details", { class: "more" }, h("summary", null, title), h("div", { class: "inner" }, body));
    appendPresent(
      main,
      more(
        "Ports",
        table(
          [
            { title: "Service", render: (r) => r[0] },
            { title: "Port", render: (r) => h("span", { class: "mono" }, r[1]) },
            { title: "Used by", render: (r) => r[2] },
          ],
          portRows,
        ),
      ),
      more(
        "Server details",
        kv([
          ["Name", st.name],
          ["Address", st.address],
          ["Certificate names", joined(st.serverNames)],
          ["Host", st.hostname + " (" + st.os + "/" + st.arch + ", " + st.cpus + " CPU)"],
          ["Started", fmtTime(st.started)],
          ["Connections by type", kinds || "none"],
          ["Events handled", String(st.events)],
          ["Data directory", h("span", { class: "mono" }, st.dataDir)],
          ["Stored files", fmtBytes(st.filesBytes) + " in " + st.files + " files"],
          ["History", fmtBytes(st.historyBytes) + " over " + st.historyDays + " days"],
        ]),
      ),
      more(
        "Certificates",
        kv([
          ["Certificate authority", st.caSubject],
          ["Fingerprint (SHA-256)", h("span", { class: "mono break" }, st.caFingerprint)],
          ["Authority valid until", fmtDate(st.caExpires)],
          ["Server certificate valid until", fmtDate(st.serverCertExpires)],
        ]),
      ),
      mesh.enabled
        ? more(
            "Meshtastic nodes",
            table(
              [
                { title: "Node", render: (r) => r.callsign || r.name || r.id },
                { title: "ID", render: (r) => h("span", { class: "mono small" }, r.id) },
                { title: "Position", render: (r) => h("span", { class: "mono small" }, fmtCoord(r.lat, r.lon)) },
                { title: "Battery", render: (r) => (r.battery ? r.battery + "%" : "-") },
                { title: "Last heard", render: (r) => fmtAgo(r.lastSeen) },
              ],
              mesh.nodes || [],
              "No mesh nodes heard yet.",
            ),
          )
        : null,
    );
  }

  async function pagePerformance(main) {
    pageHead(
      main,
      "Performance",
      "How hard this server is working. Sampled every few seconds, with the last ten minutes kept in memory.",
    );
    const body = h("div");
    main.append(body);
    const draw = (pf) => {
      const sys = pf.system || {},
        pr = pf.process || {},
        rt = pf.runtime || {},
        tr = pf.traffic || {};
      const hist = pf.history || [];
      const series = (key) => hist.map((s) => ({ t: s.t, v: Number(s[key]) || 0 }));
      const cur = pf.current || {};
      const chartPanel = (title, key, value, sub, opts) =>
        panel(
          title,
          h("span", { class: "meta" }, sub),
          h(
            "div",
            { class: "cbox" },
            h("div", { class: "now" }, h("b", null, value), h("span", null, opts.caption || "")),
            hist.length > 1
              ? lineChart(series(key), opts)
              : h("div", { class: "empty" }, "Collecting samples. The chart appears in a few seconds."),
          ),
        );
      const pctOpts = (label) => ({ label: label, max: 100, fmt: fmtPct, fmtAxis: (v) => v.toFixed(0) + "%" });
      const charts = [];
      if (pr.cpuMeasured)
        charts.push(
          chartPanel(
            "Server process CPU",
            "cpu",
            fmtPct(cur.cpu),
            "share of all " + sys.cpus + " cores",
            Object.assign(pctOpts("Server process CPU use over time"), { caption: "now" }),
          ),
        );
      if (sys.cpuMeasured)
        charts.push(
          chartPanel(
            "System CPU",
            "systemCpu",
            fmtPct(cur.systemCpu),
            "every process on the machine",
            Object.assign(pctOpts("System CPU use over time"), { caption: "now" }),
          ),
        );
      charts.push(
        chartPanel(
          "Server process memory",
          "memory",
          fmtBytes(cur.memory || pr.memory),
          pr.memoryIsRss ? "resident in RAM" : "reserved by the Go runtime",
          {
            label: "Server process memory over time",
            bytes: true,
            fmt: fmtBytes,
            fmtAxis: (v) => fmtBytes(v).replace(".0 ", " "),
            caption: "now",
          },
        ),
      );
      charts.push(
        chartPanel("Messages", "messages", fmtRate(cur.messages, "msg"), "CoT events received", {
          label: "Messages per second over time",
          fmt: (v) => fmtRate(v, "msg"),
          fmtAxis: (v) => String(Math.round(v)),
          caption: "per second now",
        }),
      );
      charts.push(
        chartPanel("Data sent", "bytesOut", fmtRate(cur.bytesOut, "B"), "to devices and links", {
          label: "Bytes sent per second over time",
          bytes: true,
          fmt: (v) => fmtRate(v, "B"),
          fmtAxis: (v) => fmtBytes(v).replace(".0 ", " "),
          caption: "now",
        }),
      );
      charts.push(
        chartPanel("Connections", "clients", String(cur.clients || 0), "devices, links and listeners", {
          label: "Connections over time",
          fmt: (v) => String(Math.round(v)),
          fmtAxis: (v) => String(Math.round(v)),
          caption: "open now",
        }),
      );
      clear(body).append(
        panel(
          "Capacity",
          h("span", { class: "meta" }, sys.hostname + ", " + sys.os + "/" + sys.arch),
          h("div", { class: "meters" }, perfMeters(pf)),
        ),
        h("div", { class: "perf" }, charts),
        h(
          "div",
          { class: "cols" },
          panel(
            "Machine",
            null,
            kv([
              ["Host", sys.hostname],
              ["System", sys.os + "/" + sys.arch],
              ["CPU cores", String(sys.cpus)],
              ["Installed memory", sys.memoryTotal ? fmtBytes(sys.memoryTotal) : "not reported on this system"],
              [
                "Available memory",
                sys.memoryAvailable !== undefined ? fmtBytes(sys.memoryAvailable) : "not reported on this system",
              ],
              [
                "Load average",
                sys.load
                  ? sys.load.map((v) => v.toFixed(2)).join("  ") + "  (1, 5, 15 min)"
                  : "not reported on this system",
              ],
              [
                "Data disk",
                sys.disk
                  ? fmtBytes(sys.disk.free) + " free of " + fmtBytes(sys.disk.total)
                  : "not reported on this system",
              ],
            ]),
          ),
          panel(
            "Server process",
            null,
            kv([
              ["Process ID", h("span", { class: "mono" }, String(pr.pid))],
              ["Running for", fmtDuration(pr.uptimeSeconds)],
              ["Memory", fmtBytes(pr.memory) + (pr.memoryIsRss ? " resident" : " reserved")],
              ["Go heap in use", fmtBytes(rt.heapInUse)],
              ["Goroutines", String(rt.goroutines)],
              ["Garbage collections", rt.gcCycles + ", " + (rt.gcPauseTotalMs || 0).toFixed(1) + " ms paused in total"],
              ["Events received", String(tr.events)],
              ["Deliveries", String(tr.delivered) + ", " + fmtBytes(tr.bytesOut) + " sent"],
              ["Go version", rt.go],
            ]),
          ),
        ),
      );
    };
    const load = async () => draw(await api("GET", "/api/performance"));
    await load();
    const timer = setInterval(() => {
      if (document.querySelector(".chart .tip[style*='block']")) return;
      load().catch(() => {});
    }, PERFORMANCE_REFRESH_MS);
    return () => clearInterval(timer);
  }

  async function pageConnect(main) {
    const info = await api("GET", "/api/connect");
    let users = [{ name: S.me.user }];
    if (S.me.admin) {
      try {
        users = (await api("GET", "/api/users")).filter((u) => !u.disabled);
      } catch (e) {
        console.warn("could not load the user list, so only your own account is offered", e);
      }
    }
    const hosts = Array.from(new Set([info.host].concat(info.hosts || []))).filter(Boolean);
    pageHead(
      main,
      "Connect a device",
      "Pick the address and account, then scan a QR code on the device, copy a connection package to it, or enter the settings by hand.",
    );
    const hostSel = select("host", hosts, info.host);
    const userSel = select(
      "cuser",
      users.map((u) => u.name),
      users.some((u) => u.name === S.me.user) ? S.me.user : users[0] && users[0].name,
    );
    main.append(
      h(
        "form",
        { class: "inline", onsubmit: (e) => e.preventDefault() },
        h("label", { for: "host" }, "Server address"),
        hostSel,
        S.me.admin ? [h("label", { for: "cuser" }, "Account"), userSel] : null,
      ),
    );
    if (S.me.admin && users.length === 0) main.append(h("p", { class: "muted" }, "Create a user first under Users."));
    const body = h("div");
    main.append(body);
    const draw = () => {
      const host = hostSel.value;
      const user = S.me.admin ? userSel.value : S.me.user;
      const tls = info.ports.tls,
        tcp = info.ports.tcp || info.ports.tcpAlt;
      const itak = (info.name || "GolangTAKServer").replace(/,/g, " ") + "," + host + "," + tls + ",SSL";
      clear(body);
      const enrollBox = h(
        "div",
        { class: "qr" },
        h("h3", null, "ATAK and WinTAK enrollment"),
        h(
          "p",
          { class: "muted small" },
          "Creates a one-time code for " + user + ". In ATAK: Settings, Network, Servers, Add, Scan QR.",
        ),
      );
      const enrollOut = h("div");
      const ipHost = /^[0-9.]+$|:/.test(host);
      if (!info.enrollTrusted || ipHost) {
        enrollBox.append(
          h(
            "div",
            { class: "notice" },
            "ATAK checks the certificate on port " +
              info.ports.enroll +
              " before it enrolls, and this server's own certificate is not one it trusts, so the QR code ends with \"TAK server cannot be verified\". Use a connection package with a certificate (it carries the trust store), or give the server a DNS name: it then gets a Let's Encrypt certificate on its own, or uses the one a reverse proxy such as Caddy or certbot already has.",
          ),
        );
      }
      enrollBox.append(
        enrollOut,
        btn(
          "Create enrollment QR code",
          async () => {
            try {
              const r = await api("POST", "/api/connect/enroll", { user: user, host: host, hours: 24 });
              clear(enrollOut).append(
                qrImg(r.atak),
                h("div", { class: "mono small break" }, r.atak),
                h(
                  "p",
                  { class: "small" },
                  "One-time code ",
                  h("b", { class: "mono" }, r.token),
                  " valid until " + fmtTime(r.expires) + ". It also works as the password in iTAK.",
                ),
              );
            } catch (e) {
              fail(e);
            }
          },
          "primary",
          "connect",
        ),
      );
      const linkBox = h(
        "div",
        { class: "qr" },
        h("h3", null, "Download link QR code"),
        h(
          "p",
          { class: "muted small" },
          "A single-use link to a complete connection package with a certificate for " +
            user +
            ". Scan it with ATAK, or open it on the device.",
        ),
      );
      const linkOut = h("div");
      const plain = checkbox("plain", false, "Use HTTP for devices that do not trust this server yet");
      linkBox.append(
        linkOut,
        h("div", { class: "small" }, plain),
        btn(
          "Create download link",
          async () => {
            try {
              const r = await api("POST", "/api/package/link", {
                type: "cert",
                user: user,
                host: host,
                minutes: 30,
                plain: body.querySelector("#plain").checked,
              });
              clear(linkOut).append(
                qrImg(r.import),
                h("div", { class: "mono small break" }, r.url),
                h(
                  "p",
                  { class: "small" },
                  "Valid once, until " + fmtTime(r.expires) + ". ",
                  btn("Copy link", () => copy(r.url), "link"),
                ),
              );
            } catch (e) {
              fail(e);
            }
          },
          "primary",
          "connect",
        ),
      );
      body.append(
        h("h2", null, "Scan a QR code"),
        h(
          "div",
          { class: "qr-grid" },
          enrollBox,
          h(
            "div",
            { class: "qr" },
            h("h3", null, "iTAK quick connect"),
            h(
              "p",
              { class: "muted small" },
              "In iTAK: Settings, Network, Servers, Connect with QR. iTAK then asks for a user name and password.",
            ),
            qrImg(itak),
            h("div", { class: "mono small" }, itak),
          ),
          linkBox,
        ),
      );
      const pkg = (type) => "/api/package?type=" + type + "&user=" + enc(user) + "&host=" + enc(host);
      body.append(
        h("h2", null, "Or copy a connection package"),
        h(
          "p",
          null,
          "Copy a package to the device and import it (ATAK: Import, Local SD; iTAK: Settings, Network, Servers, Upload server package; WinTAK: Import).",
        ),
        h(
          "div",
          { class: "toolbar" },
          linkBtn("Certificate package for " + user, pkg("cert"), "primary", "download"),
          linkBtn("Enrollment package (signs in with password)", pkg("enroll"), "", "download"),
          info.ports.tcp || info.ports.tcpAlt ? linkBtn("TCP package (unencrypted)", pkg("tcp"), "", "download") : null,
        ),
      );
      body.append(
        h("h2", null, "Or enter the settings by hand"),
        kv([
          ["Address", h("span", { class: "mono" }, host)],
          ["SSL port", h("span", { class: "mono" }, tls + "  (protocol SSL / TLS)")],
          tcp ? ["TCP port", h("span", { class: "mono" }, tcp + "  (protocol TCP, unencrypted)")] : null,
          [
            "Enrollment",
            'Enable "Enroll for client certificate" and "Use authentication", then sign in as ' +
              user +
              " (enrollment port " +
              info.ports.enroll +
              ").",
          ],
          [
            "Truststore",
            h(
              "span",
              null,
              h("a", { href: "/api/truststore.p12" }, "truststore.p12"),
              " password ",
              h("span", { class: "mono" }, info.truststorePassword),
            ),
          ],
          ["CA certificate", h("a", { href: "/api/ca.pem" }, "golangtakserver-ca.pem")],
          ["CA fingerprint", h("span", { class: "mono break small" }, info.caFingerprint)],
          info.ports.websocket
            ? [
                "WebSocket",
                h(
                  "span",
                  { class: "mono" },
                  // nosemgrep -- help text and addresses naming the ws:// scheme, not a connection
                  "ws://" +
                    (host.includes(":") ? "[" + host + "]" : host) +
                    ":" +
                    info.ports.websocket +
                    "/  (one CoT XML event per message)",
                ),
              ]
            : null,
          [
            "Update server URL",
            h(
              "span",
              { class: "mono" },
              "https://" + (host.includes(":") ? "[" + host + "]" : host) + ":" + info.ports.https + "/api/packages",
            ),
          ],
        ]),
      );
    };
    hostSel.addEventListener("change", draw);
    userSel.addEventListener("change", draw);
    draw();
  }

  async function pageMap(main) {
    if (S.me.admin)
      api("GET", "/api/repeated")
        .then((l) => (S.repeated = new Set(l.map((r) => r.uid))))
        .catch(() => {});
    main.append(h("h1", { class: "sr" }, "Map"));
    if (OPS) OPS.shown();
  }

  async function pageChat(main, params) {
    pageHead(
      main,
      "Chat",
      "Messages from the last 24 hours. What you send appears on TAK devices in the room or contact you choose.",
    );
    const log = h("div", { class: "chat-log", "aria-live": "polite" });
    const seen = new Set();
    const add = (v) => {
      if (!v.chat || seen.has(v.uid)) return;
      seen.add(v.uid);
      const none = log.querySelector(".none");
      if (none) none.remove();
      const atBottom = log.scrollTop + log.clientHeight >= log.scrollHeight - SCROLL_SLACK_PX;
      log.append(
        h(
          "div",
          { class: "msg" },
          h(
            "div",
            { class: "meta" },
            h("b", null, v.callsign || "Unknown"),
            " to " + (v.to || "All Chat Rooms") + ", " + fmtTime(v.time),
          ),
          h("div", { class: "body" }, v.chat),
        ),
      );
      if (atBottom) log.scrollTop = log.scrollHeight;
    };
    let history = [];
    try {
      history = await api("GET", "/api/cot/history?type=b-t-f&secago=86400&limit=500");
    } catch (e) {
      console.warn("could not load the chat history", e);
    }
    history.sort((a, b) => new Date(a.time) - new Date(b.time));
    history.forEach(add);
    S.chats.forEach(add);
    const to = h("select", { id: "to" }, h("option", { value: "All Chat Rooms" }, "All Chat Rooms"));
    try {
      const clients = await api("GET", "/api/clients");
      const names = Array.from(new Set(clients.map((c) => c.info && c.info.callsign).filter(Boolean))).sort();
      for (const n of names) to.append(h("option", { value: n }, n));
    } catch (e) {
      console.warn("could not load the connected callsigns", e);
    }
    if (params[0]) {
      if (![...to.options].some((o) => o.value === params[0])) to.append(h("option", { value: params[0] }, params[0]));
      to.value = params[0];
    }
    const msg = h("input", { id: "msg", placeholder: "Write a message", autocomplete: "off" });
    const form = h(
      "form",
      { class: "chat-form" },
      h("label", { for: "to", class: "skip" }, "Send to"),
      to,
      h("label", { for: "msg", class: "skip" }, "Message"),
      msg,
      h("button", { type: "submit", class: "primary" }, icon("send", 16), "Send"),
    );
    form.addEventListener("submit", async (ev) => {
      ev.preventDefault();
      const text = msg.value.trim();
      if (!text) return;
      try {
        await api("POST", "/api/chat", { message: text, to: to.value, sender: S.me.user });
        msg.value = "";
      } catch (e) {
        fail(e);
      }
    });
    if (!seen.size) log.append(h("div", { class: "none" }, "No messages in the last 24 hours."));
    main.append(log, form);
    log.scrollTop = log.scrollHeight;
    S.listeners.add((v) => {
      if (v && v.chat) add(v);
    });
    msg.focus();
  }

  async function pageClients(main) {
    pageHead(
      main,
      "Online now",
      "Devices and server links connected right now. Updates every 5 seconds.",
      btn("Connect a device", go("#/connect"), "primary", "connect"),
    );
    const box = h("div");
    const voiceBox = h("div");
    const search = searchBox(box, "Filter by callsign, user or address");
    main.append(h("div", { class: "toolbar" }, search.el), box, h("h2", null, "Voice"), voiceBox);
    const loadVoice = async () => {
      const v = await api("GET", "/api/voice");
      if (!v.enabled) {
        clear(voiceBox).append(
          h(
            "p",
            { class: "muted" },
            "The voice server is off. ",
            S.me.admin
              ? h("a", { href: "#/settings/voice" }, "Turn it on under Settings")
              : "Ask an administrator to turn it on.",
            ".",
          ),
        );
        return;
      }
      clear(voiceBox).append(
        h(
          "p",
          { class: "muted" },
          "Mumble and Mumla, including the TAK voice plugins, connect to ",
          h("span", { class: "mono" }, v.address + ":" + v.port),
          " with the same user name and password as TAK. Each group has its own channel.",
        ),
        table(
          [
            { title: "User", render: (r) => h("b", null, r.name) },
            { title: "Channel", render: (r) => r.channel || "-" },
            {
              title: "State",
              render: (r) => {
                if (r.deafened) return "deafened";
                return r.muted ? "muted" : "talking allowed";
              },
            },
            { title: "Address", render: (r) => h("span", { class: "mono small" }, r.remote) },
            { title: "Connected", render: (r) => fmtAgo(r.since) },
            S.me.admin
              ? {
                  title: "",
                  cls: "actions",
                  render: (r) =>
                    btn("Disconnect", () =>
                      confirmAction("Disconnect", "Disconnect " + r.name + " from voice?", "Disconnect", async () => {
                        await api("DELETE", "/api/voice/users/" + r.session);
                        loadVoice().catch(fail);
                      }),
                    ),
                }
              : null,
          ].filter(Boolean),
          v.users || [],
          "Nobody is on voice.",
        ),
      );
    };
    const load = async () => {
      loadVoice().catch(() => {});
      const list = await api("GET", "/api/clients");
      list.sort((a, b) =>
        ((a.info && a.info.callsign) || a.remote).localeCompare((b.info && b.info.callsign) || b.remote),
      );
      clear(box).append(
        table(
          [
            { title: "Callsign", render: (r) => (r.info && r.info.callsign) || r.name || "-" },
            { title: "User", render: (r) => r.user || "anonymous" },
            { title: "Connection", render: (r) => r.kind + (r.protocol ? " / " + r.protocol : "") },
            { title: "Address", render: (r) => h("span", { class: "mono small" }, r.remote) },
            { title: "Groups", render: (r) => joined(r.groups) },
            {
              title: "Software",
              render: (r) => (r.info ? [r.info.platform, r.info.version].filter(Boolean).join(" ") : ""),
            },
            { title: "Battery", render: (r) => (r.info && r.info.battery ? r.info.battery + "%" : "-") },
            { title: "Connected", render: (r) => fmtAgo(r.connected) },
            { title: "Last seen", render: (r) => fmtAgo(r.lastSeen) },
            { title: "In / out", cls: "nowrap", render: (r) => r.rx + " / " + r.tx },
            S.me.admin
              ? {
                  title: "",
                  cls: "actions",
                  render: (r) =>
                    r.internal
                      ? h("span", { class: "muted" }, "built in")
                      : btn("Disconnect", () =>
                          confirmAction(
                            "Disconnect",
                            "Disconnect " +
                              ((r.info && r.info.callsign) || r.remote) +
                              "? The device will usually reconnect by itself.",
                            "Disconnect",
                            async () => {
                              await api("DELETE", "/api/clients/" + r.id);
                              load().catch(fail);
                            },
                          ),
                        ),
                }
              : null,
          ].filter(Boolean),
          list,
          h("span", null, "No devices are connected. ", h("a", { href: "#/connect" }, "Connect a device"), "."),
        ),
      );
      search.apply();
    };
    await load();
    const t = setInterval(() => load().catch(() => {}), PAGE_REFRESH_MS);
    return () => clearInterval(t);
  }

  async function pageDevices(main) {
    pageHead(
      main,
      "All devices",
      "Every device that has connected, with its last known position.",
      linkBtn("Export last day of tracks (KML)", "/api/kml?secago=" + SECONDS_PER_DAY, "", "download"),
    );
    const box = h("div");
    const search = searchBox(box, "Filter by callsign, user or software");
    main.append(h("div", { class: "toolbar" }, search.el), box);
    const load = async () => {
      const list = await api("GET", "/api/devices");
      list.sort((a, b) => new Date(b.lastSeen) - new Date(a.lastSeen));
      clear(box).append(
        table(
          [
            { title: "Callsign", key: "callsign" },
            {
              title: "Status",
              render: (r) =>
                r.lastStatus === "Connected"
                  ? pill("connected", "Connected")
                  : h("span", { class: "pill" }, r.lastStatus || "Not seen"),
            },
            { title: "User", key: "user" },
            { title: "Software", render: (r) => [r.platform, r.version].filter(Boolean).join(" ") },
            { title: "Device", render: (r) => [r.device, r.os].filter(Boolean).join(" ") },
            { title: "Position", render: (r) => h("span", { class: "mono small" }, fmtCoord(r.lat, r.lon)) },
            { title: "Last seen", cls: "nowrap", render: (r) => fmtTime(r.lastSeen) },
            { title: "UID", render: (r) => h("span", { class: "mono small" }, r.uid) },
            S.me.admin
              ? {
                  title: "",
                  cls: "actions",
                  render: (r) =>
                    btn("Forget", () =>
                      confirmAction(
                        "Forget device",
                        "Remove " + (r.callsign || r.uid) + " from the device list?",
                        "Forget",
                        async () => {
                          await api("DELETE", "/api/devices/" + enc(r.uid));
                          load().catch(fail);
                        },
                      ),
                    ),
                }
              : null,
          ].filter(Boolean),
          list,
          h("span", null, "No devices have connected yet. ", h("a", { href: "#/connect" }, "Connect a device"), "."),
        ),
      );
      search.apply();
    };
    await load();
  }

  async function pageDeviceLogs(main) {
    pageHead(
      main,
      "Device logs",
      "Logs that ATAK and other TAK clients sent to this server, usually from their error report or support screens.",
      linkBtn("Download all", "/api/client-logs?id=ALL", "", "download"),
    );
    const box = h("div");
    const search = searchBox(box, "Filter by callsign, software or file");
    main.append(h("div", { class: "toolbar" }, search.el), box);
    const load = async () => {
      const list = await api("GET", "/api/client-logs");
      list.sort((a, b) => new Date(b.time) - new Date(a.time));
      clear(box).append(
        table(
          [
            { title: "Received", cls: "nowrap", render: (r) => fmtTime(r.time) },
            { title: "Callsign", render: (r) => r.callsign || r.uid },
            {
              title: "Software",
              render: (r) => [r.platform, r.majorVersion, r.minorVersion].filter(Boolean).join(" "),
            },
            { title: "File", render: (r) => h("span", { class: "mono small" }, r.filename) },
            { title: "Size", cls: "num", render: (r) => fmtBytes(r.size) },
            {
              title: "",
              cls: "actions",
              render: (r) => [
                linkBtn("Download", "/api/client-logs/" + enc(r.id), "small", "download"),
                btn(
                  "Delete",
                  () =>
                    confirmAction("Delete log", "Delete " + r.filename + "?", "Delete", async () => {
                      await api("DELETE", "/api/client-logs/" + enc(r.id));
                      load().catch(fail);
                    }),
                  "small danger",
                ),
              ],
            },
          ],
          list,
          "No device has sent a log yet. In ATAK, open Settings, Support, and send the logs to this server.",
        ),
      );
      search.apply();
    };
    await load();
  }

  async function groupNames() {
    try {
      return (await api("GET", "/api/groups")).map((g) => g.name);
    } catch (e) {
      return [];
    }
  }

  async function pageFiles(main) {
    pageHead(
      main,
      "Files",
      "Data packages and files shared with TAK devices through Data Sync and the data package server.",
    );
    const fileInput = h("input", { type: "file", id: "upfile", multiple: true });
    const groups = input("upgroups", "", { placeholder: "Groups (optional)" });
    const kw = input("upkw", "", { placeholder: "Keywords (optional)" });
    const box = h("div");
    const upload = async () => {
      if (!fileInput.files.length) return toast("Choose a file first", true);
      for (const f of fileInput.files) {
        try {
          await api(
            "POST",
            "/api/files?name=" + enc(f.name) + "&groups=" + enc(groups.value) + "&keywords=" + enc(kw.value),
            f,
          );
          toast("Uploaded " + f.name);
        } catch (e) {
          fail(e);
        }
      }
      fileInput.value = "";
      load().catch(fail);
    };
    const search = searchBox(box, "Filter files");
    main.append(
      h("h2", null, "Upload"),
      h(
        "form",
        { class: "inline", onsubmit: (e) => e.preventDefault() },
        fileInput,
        groups,
        kw,
        btn("Upload", upload, "primary", "upload"),
      ),
      h("h2", null, "Shared files"),
      h("div", { class: "toolbar" }, search.el),
      box,
    );
    const load = async () => {
      const list = await api("GET", "/api/files");
      list.sort((a, b) => new Date(b.submitted) - new Date(a.submitted));
      clear(box).append(
        table(
          [
            { title: "Name", render: (r) => h("a", { href: "/api/files/" + enc(r.uid) + "/download" }, r.name) },
            { title: "Size", cls: "nowrap", render: (r) => fmtBytes(r.size) },
            { title: "Kind", render: (r) => (r.package ? "Data package" : r.mimeType) },
            { title: "Uploaded by", key: "submitter" },
            { title: "Date", cls: "nowrap", render: (r) => fmtTime(r.submitted) },
            { title: "Groups", render: (r) => joined(r.groups) },
            { title: "Visible", render: (r) => (r.tool === "private" ? "private" : "public") },
            {
              title: "",
              cls: "actions",
              render: (r) => [
                btn("Send", () => shareFile(r)),
                btn("Edit", () => editFile(r)),
                btn("Delete", () =>
                  confirmAction("Delete file", "Delete " + r.name + "?", "Delete", async () => {
                    await api("DELETE", "/api/files/" + enc(r.uid));
                    load().catch(fail);
                  }),
                ),
              ],
            },
          ],
          list,
          "No files yet. Upload one above, or share a data package from a TAK device.",
        ),
      );
      search.apply();
    };
    const shareFile = async (r) => {
      const clients = await api("GET", "/api/clients");
      const named = clients.filter((c) => c.info && c.info.uid);
      const f = h(
        "form",
        null,
        h(
          "p",
          null,
          "Send " +
            r.name +
            " to devices. They receive a download notice. Leave all unchecked to send to everyone who can see the file.",
        ),
        named.length
          ? named.map((c) =>
              h(
                "div",
                null,
                h(
                  "label",
                  null,
                  h("input", { type: "checkbox", value: c.info.uid, class: "to" }),
                  " " + (c.info.callsign || c.info.uid),
                ),
              ),
            )
          : h("p", { class: "muted" }, "No devices are connected."),
      );
      modal("Send file", f, [
        { label: "Cancel" },
        {
          label: "Send",
          primary: true,
          run: async () => {
            const to = [...f.querySelectorAll("input.to:checked")].map((x) => x.value);
            await api("POST", "/api/files/" + enc(r.uid) + "/share", { to: to });
            toast("Sent");
          },
        },
      ]);
    };
    const editFile = (r) => {
      const f = h(
        "form",
        { class: "grid" },
        field("Name", input("fname", r.name)),
        field("Groups", input("fgroups", (r.groups || []).join(", ")), "Comma separated. Empty uses your groups."),
        field("Keywords", input("fkw", (r.keywords || []).join(", "))),
        field(
          "Visibility",
          select(
            "ftool",
            [
              ["public", "Public (listed for devices)"],
              ["private", "Private"],
            ],
            r.tool === "private" ? "private" : "public",
          ),
        ),
      );
      modal("Edit file", f, [
        { label: "Cancel" },
        {
          label: "Save",
          primary: true,
          run: async () => {
            const next = {
              name: val(f, "fname"),
              groups: splitList(val(f, "fgroups")),
              keywords: splitList(val(f, "fkw")),
              tool: val(f, "ftool"),
            };
            await api("PUT", "/api/files/" + enc(r.uid), differences(r, next));
            load().catch(fail);
          },
        },
      ]);
    };
    await load();
  }

  async function pageMissions(main, params) {
    if (params[0]) return missionDetail(main, params[0]);
    pageHead(
      main,
      "Missions",
      "Data Sync missions: shared collections of map items and files that devices subscribe to.",
      btn("New mission", () => createMission(), "primary", "plus"),
    );
    const box = h("div");
    main.append(box);
    const load = async () => {
      const list = await api("GET", "/api/missions");
      list.sort((a, b) => String(a.name).localeCompare(String(b.name)));
      clear(box).append(
        table(
          [
            { title: "Name", render: (r) => h("a", { href: "#/missions/" + enc(r.name) }, r.name) },
            { title: "Description", key: "description" },
            { title: "Groups", render: (r) => joined(r.groups) },
            { title: "Items", key: "items" },
            { title: "Files", key: "files" },
            { title: "Subscribers", key: "subscribers" },
            { title: "Created", cls: "nowrap", render: (r) => fmtDate(r.createTime) },
          ],
          list,
          "No missions yet. Create one here or from a TAK device.",
          (r) => (location.hash = "#/missions/" + enc(r.name)),
        ),
      );
    };
    const createMission = async () => {
      const names = await groupNames();
      const f = h(
        "form",
        { class: "grid" },
        field("Name", input("mname", "", { required: true })),
        field("Description", input("mdesc", "")),
        field(
          "Groups",
          input("mgroups", ""),
          "Comma separated. Empty uses your groups. Available: " + (names.join(", ") || "-"),
        ),
        field(
          "Password",
          input("mpw", "", { type: "password", autocomplete: "new-password" }),
          "Optional. Devices need it to subscribe.",
        ),
        field(
          "Default role",
          select(
            "mrole",
            [
              ["MISSION_SUBSCRIBER", "Subscriber (can add items)"],
              ["MISSION_READONLY_SUBSCRIBER", "Read only"],
              ["MISSION_OWNER", "Owner"],
            ],
            "MISSION_SUBSCRIBER",
          ),
        ),
        field("Invite only", checkbox("minv", false, "Only invited devices can subscribe")),
      );
      modal("New mission", f, [
        { label: "Cancel" },
        {
          label: "Create",
          primary: true,
          run: async () => {
            await api("POST", "/api/missions", {
              name: val(f, "mname"),
              description: val(f, "mdesc"),
              groups: splitList(val(f, "mgroups")),
              password: val(f, "mpw"),
              defaultRole: val(f, "mrole"),
              inviteOnly: val(f, "minv"),
            });
            load().catch(fail);
          },
        },
      ]);
    };
    await load();
  }

  async function missionDetail(main, name) {
    const mission = await api("GET", "/api/missions/" + enc(name));
    appendPresent(
      main,
      h("p", { class: "crumb" }, h("a", { href: "#/missions" }, "Missions"), " / " + mission.name),
      h("h1", null, mission.name),
      mission.description ? h("p", { class: "lead" }, mission.description) : null,
      h("h2", null, "Details"),
      kv([
        ["Created", fmtTime(mission.createTime)],
        ["Creator", mission.creatorUid],
        ["Groups", joined(mission.groups)],
        ["Default role", mission.defaultRole && mission.defaultRole.type],
        ["Password protected", mission.passwordProtected ? "yes" : "no"],
        ["Invite only", mission.inviteOnly ? "yes" : "no"],
        ["Keywords", joined(mission.keywords)],
      ]),
      mission.mayDelete
        ? h(
            "div",
            { class: "toolbar" },
            btn("Delete mission", () =>
              confirmAction(
                "Delete mission",
                "Delete mission " + mission.name + " for all subscribers?",
                "Delete",
                async () => {
                  await api("DELETE", "/api/missions/" + enc(mission.name));
                  location.hash = "#/missions";
                },
              ),
            ),
          )
        : null,
    );
    const contents = (mission.contents || []).map((c) => c.data || c);
    main.append(
      h("h2", null, "Files"),
      table(
        [
          { title: "Name", render: (r) => h("a", { href: "/Marti/sync/content?hash=" + enc(r.hash) }, r.name) },
          { title: "Size", render: (r) => fmtBytes(r.size) },
          { title: "Added by", render: (r) => r.submitter || "-" },
          { title: "Date", cls: "nowrap", render: (r) => fmtTime(r.submissionTime) },
        ],
        contents,
        "No files.",
      ),
    );
    main.append(
      h("h2", null, "Map items"),
      table(
        [
          { title: "UID", render: (r) => h("span", { class: "mono small" }, r.data || r.uid || r) },
          { title: "Callsign", render: (r) => (r.details && r.details.callsign) || "-" },
          { title: "Type", render: (r) => (r.details && r.details.type) || "-" },
        ],
        mission.uids || [],
        "No map items.",
      ),
    );
    main.append(
      h("h2", null, "Subscribers"),
      table(
        [
          { title: "Callsign", key: "callsign" },
          { title: "User", key: "username" },
          { title: "Role", render: (r) => (r.role && r.role.type) || r.role },
          { title: "Since", cls: "nowrap", render: (r) => fmtTime(r.created) },
          { title: "UID", render: (r) => h("span", { class: "mono small" }, r.clientUid) },
        ],
        mission.subscriptions || [],
        "No subscribers.",
      ),
    );
    const changes = (mission.missionChanges || []).slice(-100).reverse();
    main.append(
      h("h2", null, "Recent changes"),
      table(
        [
          { title: "Time", cls: "nowrap", render: (r) => fmtTime(r.timestamp) },
          { title: "Change", key: "type" },
          {
            title: "Item",
            render: (r) => (r.contentResource || r.missionFeed || r.mapLayer || {}).name || r.contentUid || "-",
          },
          { title: "By", render: (r) => r.creatorUid || "-" },
        ],
        changes,
        "No changes.",
      ),
    );
  }

  function livePlayer(path) {
    const video = h("video", { muted: true, autoplay: true, playsinline: true, controls: true, class: "live-video" });
    video.muted = true;
    const status = h("div", { class: "small muted live-status" }, "Connecting...");
    const ctrl = new AbortController();
    (async () => {
      const resp = await fetch("/api/video/live/" + path.split("/").map(enc).join("/") + "/live.mp4", {
        signal: ctrl.signal,
        credentials: "same-origin",
      });
      if (!resp.ok) {
        let msg = "HTTP " + resp.status;
        try {
          msg = (await resp.json()).error || msg;
        } catch (e) {
          // The error body was not JSON, so the status code is shown.
        }
        throw new Error(msg);
      }
      const mime = 'video/mp4; codecs="' + (resp.headers.get("X-Codec") || "avc1.42E01E") + '"';
      const MS = window.ManagedMediaSource || window.MediaSource;
      if (!MS || !MS.isTypeSupported(mime))
        throw new Error("This browser cannot play " + mime + ". Open the RTSP address in VLC or a TAK client.");
      const ms = new MS();
      video.disableRemotePlayback = true;
      video.src = URL.createObjectURL(ms);
      await new Promise((r) => ms.addEventListener("sourceopen", r, { once: true }));
      const sb = ms.addSourceBuffer(mime);
      sb.mode = "segments";
      const queue = [];
      const pump = () => {
        if (sb.updating || !queue.length || ms.readyState !== "open") return;
        const n = queue.reduce((a, b) => a + b.length, 0);
        const buf = new Uint8Array(n);
        let o = 0;
        for (const q of queue.splice(0)) {
          buf.set(q, o);
          o += q.length;
        }
        try {
          sb.appendBuffer(buf);
        } catch (e) {
          status.textContent = e.message;
        }
      };
      sb.addEventListener("updateend", () => {
        const b = video.buffered;
        if (b.length) {
          const end = b.end(b.length - 1),
            start = b.start(0);
          if (video.currentTime < start || end - video.currentTime > VIDEO_MAX_LAG_SECONDS)
            video.currentTime = Math.max(start, end - VIDEO_CATCH_UP_SECONDS);
          if (end - start > 60 && !sb.updating) {
            sb.remove(start, end - VIDEO_KEEP_SECONDS);
            return;
          }
          status.textContent = TR("Live");
          video.play().catch(() => {});
        }
        pump();
      });
      const reader = resp.body.getReader();
      for (;;) {
        const { value, done } = await reader.read();
        if (done) break;
        queue.push(value);
        pump();
      }
      status.textContent = TR("The stream ended.");
    })().catch((e) => {
      if (e.name !== "AbortError") status.textContent = e.message;
    });
    return { el: h("div", { class: "live-player" }, video, status), stop: () => ctrl.abort() };
  }

  function watchStream(st) {
    const p = livePlayer(st.path);
    const close = modal(
      st.path,
      h(
        "div",
        null,
        p.el,
        h(
          "div",
          { class: "toolbar", style: "margin-top:12px" },
          h("span", { class: "mono small break" }, st.rtsp),
          copyButton(st.rtsp),
        ),
      ),
      [{ label: "Close", run: () => p.stop() }],
    );
    const back = document.querySelector(".modal-back:last-of-type");
    if (back)
      new MutationObserver((_, obs) => {
        if (!back.isConnected) {
          p.stop();
          obs.disconnect();
        }
      }).observe(document.body, { childList: true });
    return close;
  }

  async function pageVideo(main) {
    pageHead(
      main,
      "Video",
      "Live streams on the built-in video server, and video feeds listed for TAK devices: RTSP, RTMP, SRT, UDP and HTTP.",
      btn("Add feed", () => addFeed(), "primary", "plus"),
      S.me.admin ? btn("Add pull source", () => editSource(), "", "plus") : null,
    );
    const liveBox = h("div");
    const srcBox = h("div");
    const box = h("div");
    const recBox = h("div");
    appendPresent(
      main,
      h("h2", null, "Live streams"),
      liveBox,
      h("h2", null, "Recordings"),
      recBox,
      S.me.admin ? h("h2", null, "Pull sources") : null,
      S.me.admin ? srcBox : null,
      h("h2", null, "Video feeds"),
      box,
    );
    const fmtDur = (sec) => {
      sec = Math.round(sec || 0);
      const hh = Math.floor(sec / 3600),
        mm = Math.floor((sec % 3600) / 60),
        ss = sec % 60;
      return (hh ? hh + ":" + String(mm).padStart(2, "0") : mm) + ":" + String(ss).padStart(2, "0");
    };
    const loadRecs = async () => {
      const list = await api("GET", "/api/video/recordings");
      const url = (r) => "/api/video/recordings/" + r.path.split("/").map(enc).join("/") + "/" + enc(r.file);
      clear(recBox).append(
        table(
          [
            { title: "Stream", render: (r) => h("b", null, r.path) },
            { title: "Started", cls: "nowrap", render: (r) => fmtTime(r.start) },
            { title: "Length", render: (r) => fmtDur(r.duration) },
            { title: "Size", render: (r) => fmtBytes(r.size) },
            { title: "Picture", render: (r) => (r.width ? r.width + " x " + r.height : "-") },
            {
              title: "",
              cls: "actions",
              render: (r) => [
                btn(
                  "Play",
                  () =>
                    modal(
                      r.path + ", " + fmtTime(r.start),
                      h(
                        "div",
                        { class: "live-player" },
                        h("video", {
                          class: "live-video",
                          src: url(r),
                          controls: true,
                          autoplay: true,
                          playsinline: true,
                        }),
                      ),
                      [{ label: "Close" }],
                    ),
                  "small primary",
                ),
                h("a", { class: "button small", href: url(r) + "?download=1" }, "Download"),
                S.me.admin
                  ? btn(
                      "Delete",
                      () =>
                        confirmAction(
                          "Delete recording",
                          "Delete this recording of " + r.path + "?",
                          "Delete",
                          async () => {
                            await api("DELETE", url(r));
                            loadRecs().catch(fail);
                          },
                        ),
                      "small",
                    )
                  : null,
              ],
            },
          ],
          list,
          S.me.admin
            ? h(
                "span",
                null,
                "No recordings. Select Record on a live stream, or record streams automatically under ",
                h("a", { href: "#/settings/video" }, "Settings"),
                ".",
              )
            : "No recordings.",
        ),
      );
    };
    loadRecs().catch(fail);
    let cfg = null;
    const saveSources = async (list) => {
      const vs = Object.assign({}, cfg.videoServer || {}, { sources: list });
      const r = await saverOf("/api/settings", cfg)({ videoServer: vs });
      if (r.restartRequired)
        confirmAction("Restart required", "Pull sources start after a restart. Restart now?", "Restart", async () => {
          await api("POST", "/api/restart");
          toast("Restarting");
        });
      else toast("Saved");
      loadLive().catch(fail);
    };
    const editSource = (src) => {
      const isNew = !src;
      src = src || { enabled: true, groups: [] };
      const f = h(
        "form",
        { class: "grid" },
        field("Name", input("vsname", src.name || "", { required: true, placeholder: "gate-camera" })),
        field(
          "Camera URL",
          input("vsurl", src.url || "", {
            required: true,
            placeholder: "rtsp://user:password@192.168.1.20:554/stream1",
          }),
          "RTSP or RTSPS to pull from a camera, or udp://0.0.0.0:5600 to receive MPEG-TS from a drone or encoder (multicast addresses work too). The server republishes it.",
        ),
        field(
          "Path",
          input("vspath", src.path || "", { placeholder: "cameras/gate" }),
          "Where the stream is published on this server. Empty uses the name.",
        ),
        field(
          "Groups",
          input("vsgroups", (src.groups || []).join(", ")),
          "Only these groups can watch. Empty means everyone.",
        ),
        field("Enabled", checkbox("vson", src.enabled !== false, "Pull this source")),
        field(
          "Skip certificate check",
          checkbox("vsins", src.insecure, "Do not verify the camera certificate"),
          "Only for RTSPS cameras with a self-signed certificate.",
        ),
      );
      modal(isNew ? "Add pull source" : "Edit " + src.name, f, [
        { label: "Cancel" },
        {
          label: "Save",
          primary: true,
          run: async () => {
            const next = {
              name: val(f, "vsname"),
              url: val(f, "vsurl"),
              path: val(f, "vspath"),
              groups: splitList(val(f, "vsgroups")),
              enabled: val(f, "vson"),
              insecure: val(f, "vsins") || undefined,
            };
            const list = ((cfg.videoServer || {}).sources || []).filter(
              (x) => x.name !== src.name && x.name !== next.name,
            );
            list.push(next);
            await saveSources(list);
          },
        },
      ]);
    };
    const loadLive = async () => {
      if (S.me.admin) cfg = await api("GET", "/api/settings");
      const info = await api("GET", "/api/video/streams");
      if (!info.enabled) {
        clear(liveBox).append(
          h(
            "p",
            { class: "muted" },
            "The video server is off. ",
            S.me.admin
              ? h("a", { href: "#/settings/video" }, "Turn it on under Settings")
              : "Ask an administrator to turn it on.",
            ".",
          ),
        );
      } else {
        clear(liveBox).append(
          h(
            "p",
            { class: "muted" },
            "Publish over RTSP to ",
            h("span", { class: "mono" }, info.publishURL),
            info.rtmpURL
              ? [" or, from drone apps and OBS, over RTMP to ", h("span", { class: "mono" }, info.rtmpURL)]
              : null,
            ", using a user name and password from this server. Streams appear here and in every TAK client's video list.",
          ),
          table(
            [
              {
                title: "Path",
                render: (r) =>
                  h(
                    "b",
                    null,
                    r.path,
                    r.recording ? h("span", { class: "pill problem", style: "margin-left:8px" }, "REC") : null,
                  ),
              },
              { title: "From", render: (r) => r.publisher + (r.source.startsWith("pull") ? " (pulled)" : "") },
              { title: "Codecs", render: (r) => joined(r.codecs) },
              { title: "Viewers", render: (r) => String(r.readers) },
              { title: "Received", render: (r) => fmtBytes(r.bytes) },
              { title: "Since", cls: "nowrap", render: (r) => fmtAgo(r.started) },
              {
                title: "",
                cls: "actions",
                render: (r) => [
                  r.browser ? btn("Watch", () => watchStream(r), "small primary") : null,
                  copyButton(r.rtsp, "Copy RTSP"),
                  S.me.admin
                    ? btn(
                        r.recording ? "Stop recording" : "Record",
                        async () => {
                          try {
                            await api(
                              r.recording ? "DELETE" : "POST",
                              "/api/video-record/" + r.path.split("/").map(enc).join("/"),
                            );
                            toast(r.recording ? "Recording stopped" : "Recording");
                            loadLive().catch(fail);
                          } catch (e) {
                            fail(e);
                          }
                        },
                        "small",
                      )
                    : null,
                  S.me.admin
                    ? btn(
                        "Stop",
                        () =>
                          confirmAction(
                            "Stop stream",
                            "Disconnect the publisher of " + r.path + "?",
                            "Stop",
                            async () => {
                              await api("DELETE", "/api/video/streams/" + r.path.split("/").map(enc).join("/"));
                              loadLive().catch(fail);
                            },
                          ),
                        "small",
                      )
                    : null,
                ],
              },
            ],
            info.streams,
            "No live streams. Publish one to the address above.",
          ),
        );
      }
      if (S.me.admin) {
        clear(srcBox).append(
          table(
            [
              { title: "Name", render: (r) => h("b", null, r.name) },
              { title: "Path", render: (r) => h("span", { class: "mono small" }, r.path) },
              {
                title: "State",
                render: (r) =>
                  !r.enabled
                    ? pill("disabled", "off")
                    : r.live
                      ? pill("running", "live")
                      : h(
                          "div",
                          null,
                          pill("problem", "connecting"),
                          r.error ? h("div", { class: "small muted" }, r.error) : null,
                        ),
              },
              {
                title: "",
                cls: "actions",
                render: (r) => {
                  const src = ((cfg.videoServer || {}).sources || []).find((x) => x.name === r.name);
                  return [
                    btn("Edit", () => editSource(src), "small"),
                    btn(
                      "Delete",
                      () =>
                        confirmAction("Delete source", "Delete " + r.name + "?", "Delete", () =>
                          saveSources(((cfg.videoServer || {}).sources || []).filter((x) => x.name !== r.name)),
                        ),
                      "small",
                    ),
                  ];
                },
              },
            ],
            info.sources,
            "No pull sources. Add a camera to relay it through this server.",
          ),
        );
      }
    };
    loadLive().catch(fail);
    const timer = setInterval(() => {
      if (!liveBox.isConnected) return clearInterval(timer);
      if (!document.querySelector(".modal-back")) loadLive().catch(() => {});
    }, PAGE_REFRESH_MS);
    const load = async () => {
      const list = await api("GET", "/api/video");
      clear(box).append(
        table(
          [
            { title: "Name", render: (r) => r.feed.alias },
            { title: "URL", render: (r) => h("span", { class: "mono small break" }, r.url) },
            { title: "Groups", render: (r) => joined(r.feed.groups) },
            { title: "Added by", render: (r) => r.feed.creator || "-" },
            {
              title: "",
              cls: "actions",
              render: (r) => [
                btn("Send to devices", async () => {
                  try {
                    await api("POST", "/api/video/" + enc(r.feed.uid) + "/share", {});
                    toast("Sent");
                  } catch (e) {
                    fail(e);
                  }
                }),
                btn("Delete", () =>
                  confirmAction("Delete feed", "Delete " + r.feed.alias + "?", "Delete", async () => {
                    await api("DELETE", "/api/video/" + enc(r.feed.uid));
                    load().catch(fail);
                  }),
                ),
              ],
            },
          ],
          list,
          "No video feeds.",
        ),
      );
    };
    const addFeed = () => {
      const f = h(
        "form",
        { class: "grid" },
        field("Name", input("valias", "")),
        field("URL", input("vurl", "", { required: true, placeholder: "rtsp://camera.local:554/stream" })),
        field("Groups", input("vgroups", ""), "Comma separated. Empty uses your groups."),
        field("Latitude", input("vlat", "")),
        field("Longitude", input("vlon", "")),
      );
      modal("Add video feed", f, [
        { label: "Cancel" },
        {
          label: "Add",
          primary: true,
          run: async () => {
            await api("POST", "/api/video", {
              alias: val(f, "valias"),
              url: val(f, "vurl"),
              groups: splitList(val(f, "vgroups")),
              latitude: val(f, "vlat"),
              longitude: val(f, "vlon"),
            });
            load().catch(fail);
          },
        },
      ]);
    };
    await load();
  }

  async function pageFeeds(main) {
    pageHead(
      main,
      "Feeds and layers",
      "Data feeds bring in CoT from sensors and gateways, aircraft and ships from ADS-B and AIS receivers, and Traccar trackers. Map layers are tile and WMS sources offered to TAK clients and missions.",
      btn("Add data feed", () => editFeed(), "primary", "plus"),
      btn("Add map layer", () => editLayer(), "", "plus"),
    );
    const feedBox = h("div");
    const layerBox = h("div");
    main.append(h("h2", null, "Data feeds"), feedBox, h("h2", null, "Map layers"), layerBox);
    let cfg;
    const saveFeeds = async (list) => {
      const r = await saverOf("/api/settings", cfg)({ dataFeeds: list });
      toast(r.restartRequired ? "Saved. Restart the server under Settings to apply." : "Saved");
      load().catch(fail);
    };
    const load = async () => {
      cfg = await api("GET", "/api/settings");
      const feeds = await api("GET", "/api/datafeeds");
      const layers = (await api("GET", "/Marti/api/maplayers/all")).data || [];
      clear(feedBox).append(
        table(
          [
            { title: "Name", render: (r) => h("b", null, r.name) },
            {
              title: "Type",
              render: (r) =>
                r.type === "Streaming"
                  ? ({
                      sbs: "ADS-B SBS",
                      dump1090: "ADS-B JSON",
                      ais: "AIS NMEA",
                      osmand: "Traccar Client",
                      traccar: "Traccar",
                    }[r.protocol] || (r.protocol || "").toUpperCase()) + (r.port ? " " + r.port : "")
                  : r.type,
            },
            { title: "Groups", render: (r) => joined(r.filterGroups) },
            { title: "Tags", render: (r) => joined(r.tags) },
            { title: "Messages", render: (r) => String(r.messages || 0) },
            { title: "Last data", cls: "nowrap", render: (r) => (r.lastSeen ? fmtAgo(r.lastSeen) : "-") },
            {
              title: "State",
              render: (r) => {
                if (r.error)
                  return h("div", null, pill("problem", "error"), h("div", { class: "small muted" }, r.error));
                return pill(r.enabled ? "running" : "disabled", r.enabled ? "on" : "off");
              },
            },
            {
              title: "",
              cls: "actions",
              render: (r) => {
                if (r.builtIn)
                  return h(
                    "a",
                    {
                      class: "button small",
                      href: r.uuid === "golangtakserver-meshtastic" ? "#/settings/meshtastic" : "#/settings/feeds",
                    },
                    "Settings",
                  );
                if (r.type !== "Streaming") return null;
                const own = (cfg.dataFeeds || []).find((x) => x.uuid === r.uuid);
                return [
                  btn("Edit", () => editFeed(own), "small"),
                  btn(
                    "Delete",
                    () =>
                      confirmAction(
                        "Delete data feed",
                        "Delete " + r.name + "? Missions using it stop receiving its data.",
                        "Delete",
                        () => saveFeeds((cfg.dataFeeds || []).filter((x) => x.uuid !== r.uuid)),
                      ),
                    "small",
                  ),
                ];
              },
            },
          ],
          feeds,
          "No data feeds.",
        ),
      );
      clear(layerBox).append(
        table(
          [
            {
              title: "Name",
              render: (r) =>
                h(
                  "b",
                  null,
                  r.name,
                  r.defaultLayer ? h("span", { class: "pill", style: "margin-left:8px" }, "default") : null,
                ),
            },
            { title: "Type", key: "type" },
            { title: "URL", render: (r) => h("span", { class: "mono small break" }, r.url) },
            {
              title: "Zoom",
              render: (r) =>
                r.minZoom != null || r.maxZoom != null ? (r.minZoom ?? 0) + " to " + (r.maxZoom ?? "-") : "-",
            },
            {
              title: "",
              cls: "actions",
              render: (r) => [
                btn("Edit", () => editLayer(r), "small"),
                btn(
                  "Delete",
                  () =>
                    confirmAction("Delete map layer", "Delete " + r.name + "?", "Delete", async () => {
                      await api("DELETE", "/Marti/api/maplayers/" + enc(r.uid));
                      load().catch(fail);
                    }),
                  "small",
                ),
              ],
            },
          ],
          layers,
          "No map layers. Add a tile or WMS source to offer it to TAK clients.",
        ),
      );
    };
    const editFeed = (f) => {
      const isNew = !f;
      f = f || { protocol: "tcp", enabled: true, archive: true, sync: true, groups: [], tags: [] };
      const form = h(
        "form",
        { class: "grid" },
        field("Name", input("dfname", f.name || "", { required: true, placeholder: "UAS sensors" })),
        field(
          "Protocol",
          select(
            "dfproto",
            [
              ["tcp", "CoT over TCP"],
              ["tls", "CoT over TLS with client certificates"],
              ["udp", "CoT over UDP"],
              ["mcast", "CoT over multicast UDP"],
              ["sbs", "ADS-B receiver, dump1090 or readsb port 30003"],
              ["dump1090", "ADS-B receiver web page, aircraft.json"],
              ["ais", "AIS receiver, rtl_ais or AIS-catcher NMEA"],
              ["osmand", "Traccar Client phones, OsmAnd protocol"],
              ["traccar", "Traccar server"],
            ],
            f.protocol,
          ),
        ),
        h("p", { class: "full small muted", id: "dfhelp" }),
        field("Port", input("dfport", f.port || "", { type: "number", min: 1, max: 65535 })),
        field("Address", input("dfaddr", f.address || "", { placeholder: "239.2.3.1" })),
        field("Interface", input("dfif", f.iface || "", { placeholder: "all" }), "Only for multicast feeds."),
        field("URL", input("dfurl", f.url || "", { placeholder: "http://receiver.local:8080" })),
        field(
          "User name",
          input("dfuser", f.username || "", { autocomplete: "off" }),
          "Empty uses the password as an API token.",
        ),
        field("Password", input("dfpass", f.password || "", { type: "password", autocomplete: "new-password" })),
        field(
          "Poll every",
          input("dfint", f.intervalSec || "", { type: "number", min: 1, max: 3600, placeholder: "seconds" }),
        ),
        field(
          "Groups",
          input("dfgroups", (f.groups || []).join(", ")),
          "Only these groups see the feed. Empty sends it to everyone.",
        ),
        field("Tags", input("dftags", (f.tags || []).join(", "))),
        field(
          "Options",
          h(
            "div",
            null,
            checkbox("dfon", f.enabled, "Enabled"),
            h("br"),
            checkbox("dfarch", f.archive, "Keep in track history"),
            h("br"),
            checkbox("dfsync", f.sync, "Keep the latest objects for the data feed API"),
          ),
        ),
      );
      const feedKinds = {
        tcp: { show: ["port"], help: "TAK clients and gateways connect here and send CoT." },
        tls: { show: ["port"], help: "Senders connect with a client certificate from this server." },
        udp: { show: ["port"], help: "Listens for CoT datagrams on this port." },
        mcast: {
          show: ["port", "addr", "if"],
          addr: "Multicast group",
          help: "Joins a multicast group and reads CoT from it.",
        },
        sbs: {
          show: ["port", "addr"],
          addr: "Receiver address",
          port: 30003,
          help: "Connects to the BaseStation port of dump1090, readsb or dump1090-fa on the receiver and shows the aircraft it hears.",
        },
        dump1090: {
          show: ["url", "int"],
          url: "http://receiver.local:8080",
          help: "Polls aircraft.json from the receiver's web page, such as tar1090, SkyAware or dump1090. A URL that ends in .json is used as it is.",
        },
        ais: {
          show: ["port", "addr"],
          addr: "Receiver address",
          port: 10110,
          help: "With no address, listens for NMEA sentences over UDP, which is what rtl_ais and AIS-catcher send. With an address, connects to the receiver's NMEA TCP port.",
        },
        osmand: {
          show: ["port", "pass"],
          port: 5055,
          pass: "Key",
          help: "Phones running Traccar Client report here. Set the client's server URL to http://this-server:PORT, adding ?key=KEY when a key is set. Each phone appears with its device identifier.",
        },
        traccar: {
          show: ["url", "user", "pass", "int"],
          url: "https://traccar.example.org",
          help: "Polls a Traccar server and shows the latest position of every device the account can see.",
        },
      };
      const feedInputs = {
        port: "dfport",
        addr: "dfaddr",
        if: "dfif",
        url: "dfurl",
        user: "dfuser",
        pass: "dfpass",
        int: "dfint",
      };
      const syncKind = () => {
        const k = feedKinds[val(form, "dfproto")] || feedKinds.tcp;
        for (const [w, id] of Object.entries(feedInputs)) {
          const el = form.querySelector("#" + id),
            lab = form.querySelector("label[for=" + id + "]");
          const show = k.show.includes(w) ? "" : "none";
          el.parentNode.style.display = show;
          if (lab) lab.style.display = show;
        }
        form.querySelector("label[for=dfaddr]").textContent = TR(k.addr || "Address");
        form.querySelector("label[for=dfpass]").textContent = TR(k.pass || "Password");
        form.querySelector("#dfport").placeholder = k.port ? String(k.port) : "";
        form.querySelector("#dfurl").placeholder = k.url || "";
        form.querySelector("#dfaddr").placeholder =
          { mcast: "239.2.3.1", sbs: "192.168.1.50", ais: "Empty to listen for UDP" }[val(form, "dfproto")] || "";
        form.querySelector("#dfhelp").textContent = k.help;
      };
      form.querySelector("#dfproto").addEventListener("change", syncKind);
      syncKind();
      modal(isNew ? "Add data feed" : "Edit " + f.name, form, [
        { label: "Cancel" },
        {
          label: "Save",
          primary: true,
          run: async () => {
            const next = Object.assign({}, f, {
              name: val(form, "dfname"),
              protocol: val(form, "dfproto"),
              port: num(form, "dfport"),
              address: val(form, "dfaddr") || undefined,
              iface: val(form, "dfif") || undefined,
              url: val(form, "dfurl") || undefined,
              username: val(form, "dfuser") || undefined,
              password: val(form, "dfpass") || undefined,
              intervalSec: num(form, "dfint") || undefined,
              groups: splitList(val(form, "dfgroups")),
              tags: splitList(val(form, "dftags")),
              enabled: val(form, "dfon"),
              archive: val(form, "dfarch"),
              sync: val(form, "dfsync"),
            });
            const list = (cfg.dataFeeds || []).filter((x) => !f.uuid || x.uuid !== f.uuid);
            list.push(next);
            await saveFeeds(list);
          },
        },
      ]);
    };
    const editLayer = (l) => {
      const isNew = !l;
      l = l || { type: "MapTile", enabled: true };
      const form = h(
        "form",
        { class: "grid" },
        field("Name", input("mlname", l.name || "", { required: true })),
        field(
          "Type",
          select(
            "mltype",
            [
              ["MapTile", "Tiles"],
              ["WMS", "WMS"],
              ["WMTS", "WMTS"],
            ],
            l.type,
          ),
        ),
        field(
          "URL",
          input("mlurl", l.url || "", { required: true, placeholder: "https://tile.example.org/{z}/{x}/{y}.png" }),
          "Tile URLs use {z}, {x} and {y}.",
        ),
        field("WMS layers", input("mllayers", l.layers || ""), "Only for WMS."),
        field("Minimum zoom", input("mlmin", l.minZoom ?? "", { type: "number", min: 0, max: 24 })),
        field("Maximum zoom", input("mlmax", l.maxZoom ?? "", { type: "number", min: 0, max: 24 })),
        field("Description", input("mldesc", l.description || "")),
        field(
          "Options",
          h(
            "div",
            null,
            checkbox("mlon", l.enabled, "Enabled"),
            h("br"),
            checkbox("mldef", l.defaultLayer, "Default layer"),
          ),
        ),
      );
      modal(isNew ? "Add map layer" : "Edit " + l.name, form, [
        { label: "Cancel" },
        {
          label: "Save",
          primary: true,
          run: async () => {
            const optNum = (id) => (val(form, id) === "" ? null : num(form, id));
            const next = Object.assign({}, l, {
              name: val(form, "mlname"),
              type: val(form, "mltype"),
              url: val(form, "mlurl"),
              layers: val(form, "mllayers"),
              minZoom: optNum("mlmin"),
              maxZoom: optNum("mlmax"),
              description: val(form, "mldesc"),
              enabled: val(form, "mlon"),
              defaultLayer: val(form, "mldef"),
            });
            if (isNew) await api("POST", "/Marti/api/maplayers", next);
            else await api("PUT", "/Marti/api/maplayers", { uid: l.uid, ...differences(l, next) });
            toast("Saved");
            load().catch(fail);
          },
        },
      ]);
    };
    await load();
  }

  async function pageUsers(main) {
    pageHead(
      main,
      "Users",
      "Accounts for people and devices. Users sign in to TAK clients with their name and password, or with a certificate from a connection package.",
      btn("Add user", () => addUser(), "primary", "plus"),
    );
    const box = h("div");
    const search = searchBox(box, "Filter users");
    main.append(h("div", { class: "toolbar" }, search.el), box);
    const load = async () => {
      const users = await api("GET", "/api/users");
      users.sort((a, b) => a.name.localeCompare(b.name));
      clear(box).append(
        table(
          [
            { title: "Name", render: (r) => h("b", null, r.name) },
            {
              title: "Role",
              render: (r) =>
                h(
                  "div",
                  null,
                  (r.admin ? "admin" : "user") +
                    (r.external ? ", directory" : "") +
                    (r.disabled && !r.pending ? ", disabled" : ""),
                  r.pending
                    ? h(
                        "span",
                        { class: "pill problem", style: "margin-left:6px" },
                        r.pending === "verify" ? "email not confirmed" : "waiting for approval",
                      )
                    : null,
                  r.twoFactor ? h("span", { class: "pill", style: "margin-left:6px" }, "2-step") : null,
                  r.email ? h("div", { class: "small muted" }, r.email) : null,
                ),
            },
            { title: "Callsign", key: "callsign" },
            { title: "Receives from", render: (r) => joined(r.in) },
            { title: "Sends to", render: (r) => joined(r.out) },
            { title: "Certificates", render: (r) => String((r.certs || []).filter((c) => !c.revoked).length) },
            { title: "Online", key: "online" },
            { title: "Last sign-in", cls: "nowrap", render: (r) => fmtAgo(r.lastLogin) },
            {
              title: "",
              cls: "actions",
              render: (r) => [
                r.pending === "approval"
                  ? btn(
                      "Approve",
                      async () => {
                        try {
                          await api("POST", "/api/users/" + enc(r.name) + "/approve");
                          toast("Approved");
                          load().catch(fail);
                        } catch (e) {
                          fail(e);
                        }
                      },
                      "small primary",
                    )
                  : null,
                r.twoFactor
                  ? btn(
                      "Reset 2-step",
                      () =>
                        confirmAction(
                          "Reset two-step sign-in",
                          "Let " + r.name + " sign in with only a password until they set it up again?",
                          "Reset",
                          async () => {
                            await api("DELETE", "/api/users/" + enc(r.name) + "/2fa");
                            load().catch(fail);
                          },
                        ),
                      "small",
                    )
                  : null,
                btn("Enroll QR", () => enrollQR(r.name), "small"),
                h("a", { class: "button small", href: "/api/package?type=cert&user=" + enc(r.name) }, "Package"),
                btn("Password", () => setPassword(r), "small"),
                btn("Edit", () => editUser(r), "small"),
              ],
            },
          ],
          users,
          "No users.",
        ),
      );
      search.apply();
    };
    const enrollQR = async (name) => {
      try {
        const r = await api("POST", "/api/connect/enroll", { user: name, hours: 24 });
        modal(
          "Enroll a device for " + name,
          h(
            "div",
            null,
            h(
              "p",
              null,
              "Scan with ATAK (Settings, Network, Servers, Add, Scan QR). The code works once, until " +
                fmtTime(r.expires) +
                ".",
            ),
            qrImg(r.atak),
            h(
              "p",
              { class: "small" },
              "iTAK: scan the quick connect code on the Connect page and use the one-time code ",
              h("b", { class: "mono" }, r.token),
              " as the password.",
            ),
          ),
        );
      } catch (e) {
        fail(e);
      }
    };
    const addUser = async () => {
      const names = await groupNames();
      const f = h(
        "form",
        { class: "grid" },
        field(
          "Name",
          input("uname", "", { required: true, autocomplete: "off", autocapitalize: "none" }),
          "Letters, numbers, dot, dash and underscore.",
        ),
        field(
          "Password",
          input("upw", "", { type: "password", autocomplete: "new-password" }),
          "Leave empty to generate one.",
        ),
        field(
          "Groups",
          input("ugroups", ""),
          "Comma separated; new groups are created. Existing: " + (names.join(", ") || "-"),
        ),
        field("Callsign", input("ucs", "")),
        field("Administrator", checkbox("uadmin", false, "Can manage this server")),
      );
      modal("Add user", f, [
        { label: "Cancel" },
        {
          label: "Create",
          primary: true,
          run: async () => {
            const r = await api("POST", "/api/users", {
              name: val(f, "uname"),
              password: val(f, "upw"),
              admin: val(f, "uadmin"),
              groups: splitList(val(f, "ugroups")),
              callsign: val(f, "ucs") || undefined,
            });
            load().catch(fail);
            if (r.password) {
              modal(
                "User created",
                h(
                  "div",
                  null,
                  h("p", null, "Password for " + r.user.name + ":"),
                  h("p", { class: "mono" }, h("b", null, r.password)),
                  h("p", { class: "muted" }, "Share it with the user. It is not shown again."),
                ),
                [
                  { label: "Copy password", run: () => (copy(r.password), true) },
                  { label: "Done", primary: true },
                ],
              );
            } else {
              toast("User created");
            }
          },
        },
      ]);
    };
    const editUser = async (u) => {
      const userForm = h(
        "form",
        { class: "grid" },
        field("Callsign", input("ecs", u.callsign)),
        field(
          "Team",
          select(
            "eteam",
            [
              "",
              "Cyan",
              "White",
              "Yellow",
              "Orange",
              "Magenta",
              "Red",
              "Maroon",
              "Purple",
              "Dark Blue",
              "Blue",
              "Teal",
              "Green",
              "Dark Green",
              "Brown",
            ],
            u.team,
          ),
        ),
        field(
          "Team role",
          select(
            "erole",
            ["", "Team Member", "Team Lead", "HQ", "Sniper", "Medic", "Forward Observer", "RTO", "K9"],
            u.teamRole,
          ),
        ),
        field("Receives from", input("ein", (u.in || []).join(", ")), "Groups whose traffic this user receives."),
        field("Sends to", input("eout", (u.out || []).join(", ")), "Groups this user's traffic goes to."),
        field("Administrator", checkbox("eadmin", u.admin, "Can manage this server")),
        field("Disabled", checkbox("edis", u.disabled, "Cannot sign in or connect")),
        field("Note", input("enote", u.note)),
      );
      modal("Edit " + u.name, userForm, [
        {
          label: "Delete user",
          run: () =>
            confirmAction(
              "Delete user",
              "Delete " + u.name + " and revoke all of its certificates?",
              "Delete",
              async () => {
                await api("DELETE", "/api/users/" + enc(u.name));
                load().catch(fail);
              },
            ),
        },
        {
          label: "Revoke certificates",
          run: () =>
            confirmAction(
              "Revoke certificates",
              "Revoke every certificate issued to " +
                u.name +
                "? Devices using them are disconnected and must enroll again.",
              "Revoke",
              async () => {
                const r = await api("POST", "/api/users/" + enc(u.name) + "/revoke");
                toast("Revoked " + (r.revoked || 0) + " certificate(s)");
                load().catch(fail);
              },
            ),
        },
        { label: "Cancel" },
        {
          label: "Save",
          primary: true,
          run: async () => {
            const next = {
              callsign: val(userForm, "ecs"),
              team: val(userForm, "eteam"),
              teamRole: val(userForm, "erole"),
              in: splitList(val(userForm, "ein")),
              out: splitList(val(userForm, "eout")),
              admin: val(userForm, "eadmin"),
              disabled: val(userForm, "edis"),
              note: val(userForm, "enote"),
            };
            await api("PUT", "/api/users/" + enc(u.name), differences(u, next));
            toast("Saved");
            load().catch(fail);
          },
        },
      ]);
    };
    const setPassword = (u) => {
      const f = h(
        "form",
        { class: "grid" },
        field(
          "New password",
          input("npw", "", { type: "password", autocomplete: "new-password" }),
          "At least 8 characters. Leave empty to generate one.",
        ),
      );
      modal("Password for " + u.name, f, [
        { label: "Cancel" },
        {
          label: "Set password",
          primary: true,
          run: async () => {
            let pw = val(f, "npw");
            const generated = !pw;
            if (generated) {
              const a = "abcdefghjkmnpqrstuvwxyz23456789";
              const b = new Uint8Array(16);
              crypto.getRandomValues(b);
              pw = Array.from(b, (x, i) => (i && i % 4 === 0 ? "-" : "") + a[x % a.length]).join("");
            }
            await api("PUT", "/api/users/" + enc(u.name), { password: pw });
            if (generated)
              modal("New password", h("p", { class: "mono" }, h("b", null, pw)), [
                { label: "Copy", run: () => (copy(pw), true) },
                { label: "Done", primary: true },
              ]);
            else toast("Password changed");
          },
        },
      ]);
    };
    await load();
  }

  async function pageGroups(main) {
    pageHead(
      main,
      "Groups",
      "Groups (channels) decide who sees whose traffic. Users receive from their receive groups and send to their send groups.",
    );
    const box = h("div");
    const name = input("gname", "", { placeholder: "Group name" });
    const desc = input("gdesc", "", { placeholder: "Description" });
    const form = h(
      "form",
      { class: "inline" },
      name,
      desc,
      h("button", { type: "submit", class: "primary" }, icon("plus", 16), "Add group"),
    );
    form.addEventListener("submit", async (ev) => {
      ev.preventDefault();
      try {
        await api("POST", "/api/groups", { name: name.value.trim(), description: desc.value.trim() });
        name.value = desc.value = "";
        load().catch(fail);
      } catch (e) {
        fail(e);
      }
    });
    main.append(h("h2", null, "Add a group"), form, h("h2", null, "Groups"), box);
    const load = async () => {
      const list = await api("GET", "/api/groups");
      clear(box).append(
        table(
          [
            { title: "Name", render: (r) => h("b", null, r.name) },
            { title: "Description", key: "description" },
            { title: "Members", key: "members" },
            { title: "Created", cls: "nowrap", render: (r) => fmtDate(r.created) },
            {
              title: "",
              cls: "actions",
              render: (r) =>
                r.system
                  ? h("span", { class: "muted" }, "default")
                  : btn("Delete", () =>
                      confirmAction(
                        "Delete group",
                        "Delete group " + r.name + "? Members lose access to it.",
                        "Delete",
                        async () => {
                          await api("DELETE", "/api/groups/" + enc(r.name));
                          load().catch(fail);
                        },
                      ),
                    ),
            },
          ],
          list,
        ),
      );
    };
    await load();
  }

  async function pageLinks(main) {
    pageHead(
      main,
      "Server links",
      "Share traffic in both directions with other servers: another server running this software, TAK Server, OpenTAKServer, FreeTAKServer, zyrntopo-tak-server, or any software that speaks CoT.",
      btn("Use a link code", () => joinCode(), "", "links"),
      btn("Create a link code", () => inviteCode(), "", "key"),
      btn("Add link", () => editPeer(null), "primary", "plus"),
    );
    const box = h("div");
    const fedBox = h("div");
    main.append(
      h(
        "details",
        { class: "more" },
        h("summary", null, "Which way should I link?"),
        h(
          "div",
          { class: "inner" },
          table(
            [
              { title: "Other side", render: (r) => h("b", null, r[0]) },
              { title: "How", render: (r) => r[1] },
            ],
            [
              [
                "Another server running this software",
                "Create a link code on one server and use it on the other. It sets up the encrypted connection, certificates and trust in one step.",
              ],
              [
                "TAK Server",
                "Federation: turn it on below and exchange CA certificates, or add a link to its SSL port with a client certificate it issued.",
              ],
              [
                "OpenTAKServer",
                "Add a link to its SSL port 8089 with a certificate from OpenTAKServer, or to its TCP port 8088 on a trusted network.",
              ],
              ["FreeTAKServer", "Add a link to its TCP port 8087, or its SSL port 8089 with a certificate."],
              ["zyrntopo-tak-server and browser software", "Add a WebSocket link (ws:// or wss://)."], // nosemgrep -- help text naming the schemes
            ],
          ),
        ),
      ),
      h("h2", null, "Links"),
      box,
      h("h2", null, "Federation"),
      fedBox,
    );
    const clusterBox = h("div");
    main.append(h("h2", null, "Cluster"), clusterBox);
    const loadCluster = async () => {
      const clusterStatus = await api("GET", "/api/cluster");
      const actions = h(
        "div",
        { class: "cluster-actions" },
        btn(
          clusterStatus.enabled ? "Add a node" : "Start a cluster",
          async () => {
            const r = await api("POST", "/api/cluster/invite");
            const code = h("textarea", { readOnly: true, rows: 6, style: "font-size:12px" });
            code.value = r.code;
            modal(
              "Cluster code ready",
              h(
                "div",
                null,
                h(
                  "p",
                  null,
                  "On the new server, open Server links, choose ",
                  h("b", null, "Join a cluster"),
                  " and paste this. Or run ",
                  h("span", { class: "mono" }, "golangtakserver cluster join CODE"),
                  " there.",
                ),
                code,
                h(
                  "p",
                  { class: "small muted" },
                  "The code contains this cluster's certificate authority, so send it privately. Use it on a fresh server: the new node takes the cluster's users, devices, missions and files.",
                ),
              ),
              [
                { label: "Copy code", run: () => (copy(r.code), true) },
                { label: "Done", primary: true },
              ],
            );
            loadCluster().catch(fail);
          },
          "",
          "key",
        ),
        btn(
          "Join a cluster",
          () => {
            const f = h(
              "form",
              { class: "grid" },
              field(
                "Cluster code",
                h("textarea", {
                  id: "ccode",
                  rows: 5,
                  required: true,
                  placeholder: "golangtakserver-cluster:...",
                  style: "font-size:12px",
                }),
                "Created on a node of the cluster under Server links, Cluster.",
              ),
            );
            modal("Join a cluster", f, [
              { label: "Cancel" },
              {
                label: "Join and restart",
                primary: true,
                run: async () => {
                  await api("POST", "/api/cluster/join", { code: f.querySelector("#ccode").value });
                  toast("Joined. Restarting with the cluster's certificate authority...");
                },
              },
            ]);
          },
          "",
          "links",
        ),
        clusterStatus.enabled
          ? btn(
              "Leave the cluster",
              () =>
                confirmAction(
                  "Leave the cluster",
                  "Stop sharing data and traffic with the other nodes? This server keeps its data and certificates.",
                  "Leave",
                  async () => {
                    await api("POST", "/api/cluster/leave");
                    loadCluster().catch(fail);
                  },
                ),
              "danger",
            )
          : null,
      );
      const intro = h(
        "p",
        { class: "muted" },
        clusterStatus.enabled
          ? "This server is a node of a cluster. Nodes share users, groups, certificates, missions, files and devices, and pass live traffic to each other, so devices can connect to any node."
          : "Run several servers as one: devices connect to any node, and users, certificates, missions, files and live traffic are shared. Start a cluster here, then join other servers to it.",
      );
      const rows = table(
        [
          {
            title: "Node",
            render: (n) => h("div", null, h("b", null, n.name), h("div", { class: "small muted mono" }, n.url || "")),
          },
          {
            title: "State",
            render: (n) => {
              if (n.state !== "connected") return pill("connecting", "Connecting");
              return n.synced ? pill("ok", "In sync") : pill("waiting", "Syncing");
            },
          },
          { title: "Devices", render: (n) => (n.state === "connected" ? String(n.devices) : "") },
          {
            title: "Messages",
            render: (n) =>
              n.state === "connected"
                ? Number(n.received || 0).toLocaleString() + " in, " + Number(n.sent || 0).toLocaleString() + " out"
                : n.error || "",
          },
        ],
        clusterStatus.nodes || [],
        clusterStatus.enabled ? "No other nodes are connected yet." : null,
      );
      clear(clusterBox).append(intro, actions, clusterStatus.enabled ? rows : "");
    };
    loadCluster().catch(fail);
    let cfg;
    const save = async (peers) => {
      const r = await saverOf("/api/settings", cfg)({ peers });
      if (r.restartRequired) toast("Saved. Restart the server to apply.");
      else toast("Saved");
      load().catch(fail);
    };
    const load = async () => {
      cfg = await api("GET", "/api/settings");
      const status = await api("GET", "/api/peers");
      const peers = cfg.peers || [];
      clear(box).append(
        table(
          [
            { title: "Name", render: (r) => h("b", null, r.name) },
            { title: "URL", render: (r) => h("span", { class: "mono small break" }, r.url) },
            { title: "Direction", render: (r) => r.direction || "both" },
            { title: "Groups", render: (r) => joined(r.groups) },
            {
              title: "State",
              render: (r) => {
                const s = status.find((x) => x.name === r.name);
                if (!r.enabled) return h("span", { class: "pill" }, "disabled");
                return s
                  ? h(
                      "div",
                      null,
                      pill(s.state),
                      s.error ? h("div", { class: "small muted", style: "margin-top:4px" }, s.error) : null,
                    )
                  : "-";
              },
            },
            {
              title: "",
              cls: "actions",
              render: (r) => [
                btn(r.enabled ? "Disable" : "Enable", () =>
                  save(peers.map((p) => (p.name === r.name ? Object.assign({}, p, { enabled: !p.enabled }) : p))).catch(
                    fail,
                  ),
                ),
                btn("Edit", () => editPeer(r)),
                btn("Delete", () =>
                  confirmAction("Delete link", "Delete the link " + r.name + "?", "Delete", () =>
                    save(peers.filter((p) => p.name !== r.name)),
                  ),
                ),
              ],
            },
          ],
          peers,
          h(
            "span",
            null,
            "No links yet. Linking two servers that run this software? Use ",
            h("b", null, "Create a link code"),
            " on one and ",
            h("b", null, "Use a link code"),
            " on the other.",
          ),
        ),
      );
      const fed = await api("GET", "/api/federation");
      const federation = cfg.federation || {};
      const saveFederation = saverOf("/api/settings", { federation, ports: cfg.ports });
      const form = h(
        "form",
        { class: "grid" },
        field("Enabled", checkbox("fen", federation.enabled, "Accept TAK Server federation connections")),
        field(
          "Federation v1 port",
          input("fport", cfg.ports.federation || DEFAULT_PORT.federationV1, { type: "number", min: 0, max: 65535 }),
          "TAK Server protocol version 1. 0 turns it off.",
        ),
        field(
          "Federation v2 port",
          input("fport2", cfg.ports.federationV2 || DEFAULT_PORT.federationV2, { type: "number", min: 0, max: 65535 }),
          "TAK Server protocol version 2 (gRPC). 0 turns it off.",
        ),
        field(
          "Missions",
          checkbox(
            "fmis",
            !federation.disableMissionFederation,
            "Share public missions, their files and logs over federation v2",
          ),
        ),
        field(
          "Deletes",
          checkbox("fdel", federation.allowFederatedDelete, "Let federates delete shared missions and mission content"),
        ),
        field(
          "Groups",
          input("fgroups", (federation.groups || []).join(", ")),
          "Traffic from these groups is shared with federates.",
        ),
        field(
          "Trusted CAs",
          h("textarea", { id: "fcas" }, (federation.trustedCAs || []).join("\n")),
          "PEM certificates of the federates' certificate authorities.",
        ),
        field(
          "Data feeds",
          checkbox("ffeeds", !federation.disableDataFeedFederation, "Share data feeds with federates"),
        ),
        field(
          "CA download",
          checkbox("fcad", federation.caDownload, "Let federates download this server's CA certificate"),
        ),
        field(
          "Package port",
          input("fhttps", federation.httpsPort || "", { type: "number", min: 0, max: 65535, placeholder: "8444" }),
          "Federation v1 servers send data packages to this HTTPS port.",
        ),
        field(
          "Token sign-in",
          checkbox(
            "ftok",
            (federation.tokenAuth || {}).enabled,
            "Accept federates that sign in with a token instead of mutual TLS",
          ),
        ),
        field(
          "Token port",
          input("ftokport", (federation.tokenAuth || {}).port || "", {
            type: "number",
            min: 0,
            max: 65535,
            placeholder: "9002",
          }),
        ),
        field(
          "Tokens without certificates",
          checkbox(
            "ftoknc",
            (federation.tokenAuth || {}).allowWithoutTlsCertificate,
            "Issue tokens for a certificate sent in the request, without a TLS client certificate",
          ),
          "For networks that inspect TLS traffic.",
        ),
        field(
          "File filter",
          checkbox("fff", (federation.fileFilter || {}).enabled, "Do not share files with the extensions below"),
        ),
        field(
          "Blocked extensions",
          input("ffext", ((federation.fileFilter || {}).extensions || []).join(", "), { placeholder: "pref" }),
          "Comma separated, without the dot.",
        ),
        field(
          "Reconnect catch-up",
          checkbox(
            "fdis",
            (federation.disruptionTolerance || {}).enabled,
            "Send missions' recent changes to federates that reconnect",
          ),
        ),
        field(
          "Catch-up window (seconds)",
          input("fdisrec", (federation.disruptionTolerance || {}).recencySeconds || "", {
            type: "number",
            min: 0,
            placeholder: "43200",
          }),
        ),
        field(
          "Unlimited catch-up",
          checkbox(
            "fdisun",
            (federation.disruptionTolerance || {}).unlimited,
            "Send everything that changed while the federate was away",
          ),
        ),
        h(
          "div",
          { class: "full" },
          btn(
            "Save federation settings",
            async () => {
              try {
                const pems =
                  val(form, "fcas").match(/-----BEGIN CERTIFICATE-----[\s\S]+?-----END CERTIFICATE-----/g) || [];
                const r = await saveFederation({
                  federation: Object.assign({}, federation, {
                    enabled: val(form, "fen"),
                    groups: splitList(val(form, "fgroups")),
                    trustedCAs: pems,
                    disableMissionFederation: !val(form, "fmis"),
                    allowFederatedDelete: val(form, "fdel"),
                    disableDataFeedFederation: !val(form, "ffeeds"),
                    caDownload: val(form, "fcad"),
                    httpsPort: num(form, "fhttps"),
                    tokenAuth: Object.assign({}, federation.tokenAuth, {
                      enabled: val(form, "ftok"),
                      port: num(form, "ftokport"),
                      allowWithoutTlsCertificate: val(form, "ftoknc"),
                    }),
                    fileFilter: {
                      enabled: val(form, "fff"),
                      extensions: splitList(val(form, "ffext")).map((x) => x.replace(/^\./, "")),
                    },
                    disruptionTolerance: Object.assign({}, federation.disruptionTolerance, {
                      enabled: val(form, "fdis"),
                      recencySeconds: num(form, "fdisrec"),
                      unlimited: val(form, "fdisun"),
                    }),
                  }),
                  ports: Object.assign({}, cfg.ports, {
                    federation: num(form, "fport"),
                    federationV2: num(form, "fport2"),
                  }),
                });
                toast(r.restartRequired ? "Saved. Restart the server under Settings to apply." : "Saved");
              } catch (e) {
                fail(e);
              }
            },
            "primary",
          ),
        ),
      );
      clear(fedBox).append(
        h(
          "p",
          null,
          "Federation shares traffic with TAK Server instances that connect with mutual TLS. Give the other side this server's CA certificate (",
          h("a", { href: "/api/ca.pem" }, "download"),
          ") and add theirs below. To connect out to a federation server, add a link with a fed:// URL for version 1 or fed2:// for version 2.",
        ),
        table(
          [
            { title: "Federate", key: "name" },
            { title: "Address", key: "remote" },
            { title: "Protocol", render: (r) => h("span", { class: "pill" }, r.version || "v1") },
            { title: "Direction", key: "direction" },
            { title: "Contacts", key: "contacts" },
            { title: "Since", render: (r) => fmtAgo(r.since) },
          ],
          (fed && fed.federates) || [],
          "No federates connected.",
        ),
        form,
        fedCAPanel(cfg),
        hubPanel(cfg.federationHub || {}, [
          ...peers.map((p) => p.name),
          ...((fed && fed.federates) || []).map((f) => f.name),
        ]),
        hubGraphPanel(cfg.federationHub || {}),
      );
    };
    const hubPanel = (hub, names) => {
      const rules = (hub.rules || []).slice();
      const saveHub = async (next) => {
        await saverOf("/api/settings", { federationHub: hub })({ federationHub: next });
        toast("Saved");
        load().catch(fail);
      };
      const editRule = (idx) => {
        const r = idx >= 0 ? rules[idx] : { from: "", to: "*", types: [] };
        const list = h(
          "datalist",
          { id: "hubnames" },
          ["*", ...new Set(names)].map((n) => h("option", { value: n })),
        );
        const f = h(
          "form",
          { class: "grid" },
          list,
          field(
            "From",
            input("hfrom", r.from, { required: true, list: "hubnames", placeholder: "partner-a or *" }),
            "Link or federate name the traffic comes from. * matches any; names may end with *.",
          ),
          field("To", input("hto", r.to, { required: true, list: "hubnames", placeholder: "partner-b or *" })),
          field(
            "Only these types",
            input("htypes", (r.types || []).join(", "), { placeholder: "a-f-*, b-t-f" }),
            "Optional CoT types, comma separated. Empty passes everything.",
          ),
        );
        modal(idx >= 0 ? "Edit rule" : "Add rule", f, [
          { label: "Cancel" },
          {
            label: "Save",
            primary: true,
            run: async () => {
              const next = { from: val(f, "hfrom"), to: val(f, "hto"), types: splitList(val(f, "htypes")) };
              if (idx >= 0) rules[idx] = next;
              else rules.push(next);
              await saveHub(Object.assign({}, hub, { rules }));
            },
          },
        ]);
      };
      const on = checkbox("hub_on", hub.enabled, "Route traffic between links and federates only as the rules allow");
      const broker = checkbox(
        "hub_broker",
        hub.brokerOnly,
        "Broker only: do not show federated traffic on this server's own devices",
      );
      const toggles = h("form", { class: "grid" }, field("Federation hub", on), field("Broker", broker));
      for (const el of toggles.querySelectorAll("input"))
        el.addEventListener("change", () =>
          saveHub({ enabled: val(toggles, "hub_on"), brokerOnly: val(toggles, "hub_broker"), rules }).catch(fail),
        );
      return h(
        "div",
        null,
        h("h2", null, "Federation hub"),
        h(
          "p",
          { class: "muted" },
          "Act as a hub between other servers: each partner links or federates here once, and the rules decide whose traffic reaches whom. Without the hub, traffic flows between all links that share groups.",
        ),
        toggles,
        table(
          [
            { title: "From", render: (r) => h("b", null, r.from) },
            { title: "To", render: (r) => h("b", null, r.to) },
            { title: "Types", render: (r) => ((r.types || []).length ? r.types.join(", ") : "All") },
            {
              title: "",
              render: (r) =>
                h(
                  "div",
                  { class: "cluster-actions" },
                  btn("Edit", () => editRule(rules.indexOf(r)), "small", "edit"),
                  btn(
                    "Delete",
                    () => {
                      rules.splice(rules.indexOf(r), 1);
                      saveHub(Object.assign({}, hub, { rules })).catch(fail);
                    },
                    "small danger",
                    "trash",
                  ),
                ),
            },
          ],
          rules,
          "No rules yet. With the hub on and no rules, links and federates do not pass traffic to each other.",
        ),
        h(
          "div",
          { class: "cluster-actions" },
          btn("Add rule", () => editRule(-1), "primary", "plus"),
        ),
      );
    };
    const inviteCode = () => {
      const f = h(
        "form",
        { class: "grid" },
        field(
          "Other server",
          input("iname", "", { required: true, placeholder: "hq" }),
          "A short name for the server that will connect here, for example hq or partner-team.",
        ),
        field(
          "Groups",
          input("igroups", ""),
          "Groups the other server's traffic goes to, comma separated. Empty means the default group.",
        ),
      );
      const addr = (cfg && cfg.address) || "";
      if (!addr || /^(127\.|localhost$|::1$)/.test(addr)) {
        f.prepend(
          h(
            "div",
            { class: "notice inv full" },
            "This server's address is " +
              (addr || TR("not set")) +
              ". The other server must be able to reach it; set the public address under Settings, General first.",
          ),
        );
      }
      modal("Create a link code", f, [
        { label: "Cancel" },
        {
          label: "Create code",
          primary: true,
          run: async () => {
            const r = await api("POST", "/api/links/invite", {
              name: val(f, "iname"),
              groups: splitList(val(f, "igroups")),
            });
            const code = h("textarea", { readOnly: true, rows: 6, style: "font-size:12px" });
            code.value = r.code;
            modal(
              "Link code ready",
              h(
                "div",
                null,
                h(
                  "p",
                  null,
                  "On the other server, open Server links, choose ",
                  h("b", null, "Use a link code"),
                  " and paste this. Or run ",
                  h("span", { class: "mono" }, "golangtakserver peer join CODE"),
                  " there.",
                ),
                code,
                h(
                  "p",
                  { class: "small muted" },
                  "It connects to " +
                    r.url +
                    " and is valid until " +
                    fmtDate(r.expires) +
                    ". Anyone with the code can link to this server, so send it privately. To cut the link later, delete the user " +
                    r.user +
                    ".",
                ),
              ),
              [
                { label: "Copy code", run: () => (copy(r.code), true) },
                { label: "Done", primary: true },
              ],
            );
            load().catch(fail);
          },
        },
      ]);
    };
    const joinCode = () => {
      const f = h(
        "form",
        { class: "grid" },
        field(
          "Link code",
          h("textarea", {
            id: "jcode",
            rows: 5,
            required: true,
            placeholder: "golangtakserver-link:...",
            style: "font-size:12px",
          }),
          "Created on the other server under Server links, Create a link code.",
        ),
        field(
          "Name",
          input("jname", ""),
          "Optional. A short name for the link; the other server's name is used if empty.",
        ),
        field(
          "Groups",
          input("jgroups", ""),
          "Groups whose traffic is shared over the link, comma separated. Empty means the default group.",
        ),
      );
      modal("Use a link code", f, [
        { label: "Cancel" },
        {
          label: "Link servers",
          primary: true,
          run: async () => {
            const r = await api("POST", "/api/links/join", {
              code: f.querySelector("#jcode").value,
              name: val(f, "jname"),
              groups: splitList(val(f, "jgroups")),
            });
            toast("Linked as " + r.name + ". Connecting...");
            load().catch(fail);
            setTimeout(() => load().catch(() => {}), LIVE_REFRESH_MS);
          },
        },
      ]);
    };
    const kinds = [
      [
        "golangtakserver",
        "Another server running this software",
        "tls://HOST:8089",
        "Easiest: use a link code instead. Otherwise sign in with a user name and password from the other server.",
      ],
      [
        "takserver",
        "TAK Server",
        "tls://HOST:8089",
        "Use a client certificate (.p12) issued by the TAK Server and its truststore. For federation use fed2://HOST:9001 (version 2) or fed://HOST:9000 (version 1) and give each side the other's CA.",
      ],
      [
        "takfed2",
        "TAK Server federation v2",
        "fed2://HOST:9001",
        "TAK Server federation version 2 over gRPC. This server presents its own certificate; give the TAK Server this server's CA and add the TAK Server's CA under Federation.",
      ],
      [
        "takfed1",
        "TAK Server federation v1",
        "fed://HOST:9000",
        "TAK Server federation version 1. This server presents its own certificate; exchange CA certificates with the other side.",
      ],
      [
        "ots",
        "OpenTAKServer",
        "tls://HOST:8089",
        "Use a certificate from OpenTAKServer, or tcp://HOST:8088 for its unencrypted port on a trusted network.",
      ],
      [
        "fts",
        "FreeTAKServer",
        "tcp://HOST:8087",
        "FreeTAKServer accepts CoT on TCP 8087, or SSL on 8089 with a certificate.",
      ],
      [
        "ws",
        "zyrntopo-tak-server or WebSocket software",
        "wss://HOST/",
        // nosemgrep -- help text and addresses naming the ws:// scheme, not a connection
        "One CoT XML event per WebSocket message. Use ws:// for unencrypted connections.",
      ],
      [
        "other",
        "Other CoT software",
        "tcp://HOST:PORT",
        // nosemgrep -- help text and addresses naming the ws:// scheme, not a connection
        "tcp://, tls:// (or ssl://), ws://, wss://, udp://, fed:// (federation v1), fed2:// (federation v2).",
      ],
    ];
    const editPeer = (p) => {
      const isNew = !p;
      p = p || { enabled: true, direction: "both", groups: [] };
      const urlInput = input("purl", p.url, { required: true, placeholder: "tls://tak.example.org:8089" });
      const urlField = field(
        "URL",
        urlInput,
        // nosemgrep -- help text and addresses naming the ws:// scheme, not a connection
        "tcp://, tls:// (or ssl://), ws://, wss://, udp://, fed:// (federation v1), fed2:// (federation v2).",
      );
      const hint = urlField[1].querySelector(".hint");
      let template = "";
      const kindSel = select(
        "pkind",
        kinds.map((k) => [k[0], k[1]]),
        "golangtakserver",
      );
      const applyKind = () => {
        const k = kinds.find((x) => x[0] === kindSel.value);
        if (!urlInput.value || urlInput.value === template) urlInput.value = k[2];
        template = k[2];
        urlInput.placeholder = k[2];
        hint.textContent = TR(k[3]) + " " + TR("Replace HOST with the other server's address.");
      };
      kindSel.addEventListener("change", applyKind);
      const linkForm = h(
        "form",
        { class: "grid" },
        isNew ? field("Other side", kindSel) : null,
        field("Name", input("pname", p.name, { required: true, readOnly: !isNew })),
        urlField,
        field(
          "Direction",
          select(
            "pdir",
            [
              ["both", "Both ways"],
              ["out", "Send only"],
              ["in", "Receive only"],
            ],
            p.direction || "both",
          ),
        ),
        field(
          "Groups",
          input("pgroups", (p.groups || []).join(", ")),
          "Traffic from these groups is sent; received traffic goes to them. Empty means the default group.",
        ),
        field("User name", input("puser", p.username || "", { autocomplete: "off" })),
        field("Password", input("ppw", p.password || "", { type: "password", autocomplete: "new-password" })),
        field("Client certificate", input("pcert", p.certFile || ""), "Path on this server to a .p12 or PEM file."),
        field(
          "Certificate password",
          input("pcertpw", p.certPassword || "", { type: "password", autocomplete: "new-password" }),
        ),
        field(
          "Trusted CA",
          input("ptrust", p.trustFile || ""),
          "Path on this server to the other server's CA (.pem or .p12).",
        ),
        field(
          "Options",
          h(
            "div",
            null,
            checkbox("pins", p.insecure, "Do not verify the other server's certificate"),
            h("br"),
            checkbox("pnop", p.noPresence, "Do not announce this server as a contact"),
          ),
        ),
        field(
          "Area",
          input("parea", p.area || "", { placeholder: "south, west, north, east" }),
          "Optional. Only share and accept map items inside this box, for example 34.0, -118.5, 34.3, -118.1. Chat, alerts and direct messages always pass.",
        ),
      );
      if (isNew) applyKind();
      modal(isNew ? "Add server link" : "Edit " + p.name, linkForm, [
        { label: "Cancel" },
        {
          label: "Save",
          primary: true,
          run: async () => {
            const next = Object.assign({}, p, {
              name: val(linkForm, "pname"),
              url: val(linkForm, "purl"),
              direction: val(linkForm, "pdir"),
              groups: splitList(val(linkForm, "pgroups")),
              username: val(linkForm, "puser") || undefined,
              password: val(linkForm, "ppw") || undefined,
              certFile: val(linkForm, "pcert") || undefined,
              certPassword: val(linkForm, "pcertpw") || undefined,
              trustFile: val(linkForm, "ptrust") || undefined,
              insecure: val(linkForm, "pins") || undefined,
              noPresence: val(linkForm, "pnop") || undefined,
              area: val(linkForm, "parea") || undefined,
              enabled: p.enabled !== false,
            });
            const peers = (cfg.peers || []).filter((x) => x.name !== next.name);
            peers.push(next);
            await save(peers);
          },
        },
      ]);
    };
    await load();
  }

  async function pagePlugins(main) {
    pageHead(
      main,
      "Plugins and profiles",
      "Run your own programs alongside the server, publish ATAK plugins through the update server, and push settings to devices.",
    );
    const spBox = h("div");
    main.append(
      h("h2", null, "Server plugins"),
      h(
        "p",
        null,
        "Programs that run next to this server and use its API: bots, bridges to other systems, alerting, logging. The server starts them, gives each one an API token, and restarts them if they stop. For safety, plugins are installed only on the server itself, with ",
        h("span", { class: "mono" }, "golangtakserver plugin install FOLDER, ZIP or URL"),
        " or ",
        h("span", { class: "mono" }, "golangtakserver plugin add NAME COMMAND"),
        ". Plugins with a settings form can be configured here, and plugins with pages appear in the menu.",
      ),
      spBox,
    );
    const showLogs = async (name) => {
      const view = h("div", { class: "log-view", style: "height:50vh" });
      const fill = async () => {
        const lines = await api("GET", "/api/server-plugins/" + enc(name) + "/logs");
        clear(view).append(
          ...lines.map((l) => h("div", { class: /GolangTAKServer: .*(exited|failed)/.test(l) ? "warn" : "" }, l)),
        );
        view.scrollTop = view.scrollHeight;
      };
      await fill();
      const t = setInterval(() => fill().catch(() => {}), LIVE_REFRESH_MS);
      const close = modal("Output of " + name, view, [{ label: "Close", primary: true }]);
      const obs = new MutationObserver(() => {
        if (!document.body.contains(view)) {
          clearInterval(t);
          obs.disconnect();
        }
      });
      obs.observe(document.body, { childList: true });
      return close;
    };
    const pluginSettings = (r) => {
      const vals = r.settings || {};
      const f = h(
        "form",
        { class: "grid" },
        r.schema.map((st) => {
          const id = "ps_" + st.key;
          const v = vals[st.key] ?? st.default ?? "";
          let el;
          if (st.type === "bool") el = checkbox(id, v === "true", st.label || st.key);
          else if (st.type === "select") el = select(id, [["", "-"]].concat((st.options || []).map((o) => [o, o])), v);
          else if (st.type === "textarea") el = h("textarea", { id: id, rows: 4 }, v);
          else
            el = input(id, v, {
              type: { number: "number", secret: "password" }[st.type] || "text",
              required: !!st.required,
              autocomplete: "off",
            });
          return field(st.type === "bool" ? "" : st.label || st.key, el, st.help);
        }),
      );
      modal("Settings for " + r.name, f, [
        { label: "Cancel" },
        {
          label: "Save",
          primary: true,
          run: async () => {
            const body = {};
            for (const st of r.schema) {
              const el = f.querySelector("#ps_" + CSS.escape(st.key));
              body[st.key] = st.type === "bool" ? String(el.checked) : el.value;
            }
            await api("PUT", "/api/server-plugins/" + enc(r.name) + "/settings", differences(vals, body));
            toast("Saved. The plugin restarts with the new settings.");
            setTimeout(() => loadServerPlugins().catch(() => {}), 1000);
          },
        },
      ]);
    };
    const loadServerPlugins = async () => {
      const list = await api("GET", "/api/server-plugins");
      clear(spBox).append(
        table(
          [
            {
              title: "Name",
              render: (r) =>
                h(
                  "div",
                  null,
                  h("b", null, r.name),
                  r.version ? h("span", { class: "muted small" }, " " + r.version) : null,
                  r.description ? h("div", { class: "small muted" }, r.description) : null,
                ),
            },
            {
              title: "State",
              render: (r) =>
                h(
                  "div",
                  null,
                  r.state === "disabled" ? h("span", { class: "pill" }, "disabled") : pill(r.state),
                  r.lastExit && r.state !== "running"
                    ? h("div", { class: "small muted", style: "margin-top:4px" }, r.lastExit)
                    : null,
                ),
            },
            { title: "Process", cls: "num", render: (r) => (r.pid ? String(r.pid) : "-") },
            { title: "Restarts", cls: "num", render: (r) => String(r.restarts) },
            {
              title: "Command",
              render: (r) => h("span", { class: "mono small break" }, [r.command].concat(r.args || []).join(" ")),
            },
            {
              title: "",
              cls: "actions",
              render: (r) => [
                r.url && r.state === "running"
                  ? h("a", { class: "button small primary", href: "#/plugin/" + enc(r.name) }, "Open")
                  : null,
                r.schema && r.schema.length ? btn("Settings", () => pluginSettings(r), "small") : null,
                btn("Output", () => showLogs(r.name).catch(fail), "small"),
                btn(
                  "Restart",
                  async () => {
                    await api("POST", "/api/server-plugins/" + enc(r.name) + "/restart").catch(fail);
                    setTimeout(() => loadServerPlugins().catch(() => {}), PLUGIN_RELOAD_MS);
                  },
                  "small",
                ),
                btn(
                  r.enabled ? "Disable" : "Enable",
                  async () => {
                    await api(
                      "POST",
                      "/api/server-plugins/" + enc(r.name) + "/" + (r.enabled ? "disable" : "enable"),
                    ).catch(fail);
                    setTimeout(() => loadServerPlugins().catch(() => {}), PLUGIN_RELOAD_MS);
                  },
                  "small",
                ),
              ],
            },
          ],
          list,
          h(
            "span",
            null,
            "No server plugins. On the server run ",
            h("span", { class: "mono" }, "golangtakserver plugin add NAME COMMAND"),
            " to add one.",
          ),
        ),
      );
    };
    await loadServerPlugins();
    const spTimer = setInterval(() => loadServerPlugins().catch(() => {}), PAGE_REFRESH_MS);
    main.append(h("h2", null, "ATAK plugins"));
    const cfg = await api("GET", "/api/connect");
    const url =
      "https://" + (cfg.host.includes(":") ? "[" + cfg.host + "]" : cfg.host) + ":" + cfg.ports.https + "/api/packages";
    main.append(
      h(
        "p",
        null,
        "In ATAK: Settings, Plugins (or Tool Preferences, Package Management), Update Server URL: ",
        h("span", { class: "mono" }, url),
      ),
    );
    const apk = h("input", { type: "file", accept: ".apk", id: "apk" });
    const pbox = h("div");
    main.append(
      h(
        "form",
        { class: "inline", onsubmit: (e) => e.preventDefault() },
        apk,
        btn(
          "Upload APK",
          async () => {
            if (!apk.files.length) return toast("Choose an APK first", true);
            try {
              const f = apk.files[0];
              const r = await api("POST", "/api/plugins?file=" + enc(f.name), f);
              toast("Published " + r.name + " " + r.version);
              apk.value = "";
              loadPlugins().catch(fail);
            } catch (e) {
              fail(e);
            }
          },
          "primary",
          "upload",
        ),
      ),
      pbox,
    );
    const loadPlugins = async () => {
      const list = await api("GET", "/api/plugins");
      clear(pbox).append(
        table(
          [
            { title: "Name", key: "name" },
            { title: "Package", render: (r) => h("span", { class: "mono small" }, r.package) },
            { title: "Version", render: (r) => r.version + " (" + r.revision + ")" },
            { title: "Platform", key: "platform" },
            { title: "Size", render: (r) => fmtBytes(r.size) },
            { title: "Updated", cls: "nowrap", render: (r) => fmtDate(r.updated) },
            {
              title: "",
              cls: "actions",
              render: (r) =>
                btn("Delete", () =>
                  confirmAction(
                    "Delete plugin",
                    "Remove " + r.name + " from the update server?",
                    "Delete",
                    async () => {
                      await api("DELETE", "/api/plugins/" + enc(r.id));
                      loadPlugins().catch(fail);
                    },
                  ),
                ),
            },
          ],
          list,
          "No plugins published.",
        ),
      );
    };
    const prbox = h("div");
    main.append(
      h("h2", null, "Device profile"),
      h(
        "p",
        null,
        "Settings sent to devices as a data package. Choose whether each applies at enrollment, at every connection, or both.",
      ),
      h(
        "div",
        { class: "toolbar" },
        btn("Add setting", () => addPref(), "primary", "plus"),
      ),
      prbox,
    );
    const loadProfiles = async () => {
      const list = await api("GET", "/api/profiles");
      clear(prbox).append(
        table(
          [
            { title: "Kind", key: "kind" },
            { title: "Setting", render: (r) => h("span", { class: "mono small" }, r.kind === "file" ? r.name : r.key) },
            {
              title: "Value",
              render: (r) =>
                h("span", { class: "mono small break" }, r.kind === "file" ? fmtBytes(r.size || 0) : r.value),
            },
            {
              title: "Applies",
              render: (r) =>
                [r.enrollment ? "enrollment" : "", r.connection ? "connection" : ""].filter(Boolean).join(", ") || "-",
            },
            { title: "Only for", render: (r) => r.group || r.clientUid || "everyone" },
            {
              title: "",
              cls: "actions",
              render: (r) =>
                btn("Delete", () =>
                  confirmAction("Delete setting", "Delete this profile entry?", "Delete", async () => {
                    await api("DELETE", "/api/profiles/" + enc(r.id));
                    loadProfiles().catch(fail);
                  }),
                ),
            },
          ],
          list,
          "No profile settings.",
        ),
      );
    };
    const addPref = () => {
      const f = h(
        "form",
        { class: "grid" },
        field("Preference key", input("pkey", "", { placeholder: "locationCallsign" })),
        field("Value", input("pval", "")),
        field(
          "Type",
          select(
            "pclass",
            [
              ["String", "Text"],
              ["Boolean", "true / false"],
              ["Integer", "Whole number"],
              ["Float", "Number"],
              ["Long", "Long number"],
            ],
            "String",
          ),
        ),
        field("Group", input("pgroup", ""), "Optional. Only users in this group receive it."),
        field(
          "Applies",
          h("div", null, checkbox("penr", true, "At enrollment"), " ", checkbox("pcon", false, "At every connection")),
        ),
        field(
          "Tool",
          input("ptool", "", { placeholder: "for example missions" }),
          "Optional. Only sent when a TAK tool or plugin asks for its own profile by this name.",
        ),
      );
      modal("Add profile setting", f, [
        { label: "Cancel" },
        {
          label: "Add",
          primary: true,
          run: async () => {
            await api("POST", "/api/profiles", {
              kind: "pref",
              key: val(f, "pkey"),
              value: val(f, "pval"),
              class: val(f, "pclass"),
              group: val(f, "pgroup"),
              enrollment: val(f, "penr"),
              connection: val(f, "pcon"),
              tool: val(f, "ptool"),
            });
            loadProfiles().catch(fail);
          },
        },
      ]);
    };
    await Promise.all([loadPlugins(), loadProfiles()]);
    return () => clearInterval(spTimer);
  }

  function fmtWhitelist(list) {
    return (list || [])
      .map((w) =>
        [
          w.domain || "*",
          w.token ? "token=" + w.token : "",
          w.group ? "group=" + w.group : "",
          (w.groups || []).length ? "groups=" + w.groups.join(",") : "",
          w.privateGroup ? "private" : "",
        ]
          .filter(Boolean)
          .join(" "),
      )
      .join("\n");
  }

  function parseWhitelist(text) {
    return String(text || "")
      .split("\n")
      .map((l) => l.trim())
      .filter(Boolean)
      .map((l) => {
        const parts = l.split(/\s+/);
        const w = { domain: parts[0] === "*" ? "" : parts[0] };
        for (const p of parts.slice(1)) {
          const i = p.indexOf("=");
          const k = (i < 0 ? p : p.slice(0, i)).toLowerCase();
          const v = i < 0 ? "" : p.slice(i + 1);
          if (k === "token") w.token = v;
          else if (k === "group") w.group = v;
          else if (k === "groups")
            w.groups = v
              .split(",")
              .map((x) => x.trim())
              .filter(Boolean);
          else if (k === "private") w.privateGroup = true;
        }
        return w;
      });
  }

  function inputsEditor(initial) {
    let list = (initial || []).slice();
    const saveInputs = saverOf("/api/settings", { inputs: initial });
    const box = h("div", { class: "full" });
    const protos = [
      ["tls", "TLS (SSL)"],
      ["quic", "QUIC"],
      ["tcp", "TCP"],
      ["stcp", "Streaming TCP"],
      ["udp", "UDP"],
      ["mcast", "Multicast UDP"],
    ];
    const auths = [
      ["", "Default for the protocol"],
      ["x509", "Client certificate"],
      ["file", "User name and password"],
      ["ldap", "Directory (LDAP)"],
      ["oauth", "Single sign-on token"],
      ["anonymous", "Anonymous"],
    ];
    const save = async (next) => {
      await saveInputs({ inputs: next });
      list = next;
      toast("Saved");
      render();
    };
    const edit = (idx) => {
      const r = idx >= 0 ? list[idx] : { name: "", protocol: "tls", port: "", auth: "", filterGroups: [] };
      const f = h(
        "form",
        { class: "grid" },
        field("Name", input("in_name", r.name, { required: true, placeholder: "stdquic" })),
        field("Protocol", select("in_proto", protos, r.protocol || "tls")),
        field("Port", input("in_port", r.port, { type: "number", min: 1, max: 65535, required: true })),
        field("Authentication", select("in_auth", auths, r.auth || "")),
        field(
          "Groups",
          input("in_groups", (r.filterGroups || []).join(", ")),
          "Traffic on this input goes to these groups, comma separated. Empty uses each user's own groups.",
        ),
        field(
          "Multicast group",
          input("in_group", r.group || "", { placeholder: "239.2.3.1" }),
          "Only for multicast inputs.",
        ),
        field("Interface", input("in_iface", r.iface || "", { placeholder: "all" }), "Only for multicast inputs."),
        field(
          "QUIC idle timeout (seconds)",
          input("in_quic", r.quicConnectionTimeoutSeconds || "", { type: "number", min: 0, placeholder: "30" }),
          "Only for QUIC inputs.",
        ),
        field(
          "Area",
          input("in_area", r.area || "", { placeholder: "south, west, north, east" }),
          "Optional. Only accept map items inside this box.",
        ),
        field("History", checkbox("in_arch", !r.noArchive, "Keep this input's traffic in history")),
        field("Archive only", checkbox("in_archonly", r.archiveOnly, "Record traffic without sharing it")),
        field("Enabled", checkbox("in_on", !r.disabled, "Listen on this input")),
      );
      modal(idx >= 0 ? "Edit input" : "Add input", f, [
        { label: "Cancel" },
        {
          label: "Save",
          primary: true,
          run: async () => {
            const next = {
              name: val(f, "in_name"),
              protocol: val(f, "in_proto"),
              port: num(f, "in_port"),
              auth: val(f, "in_auth"),
              filterGroups: splitList(val(f, "in_groups")),
              group: val(f, "in_group"),
              iface: val(f, "in_iface"),
              quicConnectionTimeoutSeconds: num(f, "in_quic"),
              area: val(f, "in_area"),
              noArchive: !val(f, "in_arch"),
              archiveOnly: val(f, "in_archonly"),
              disabled: !val(f, "in_on"),
            };
            const copy = list.slice();
            if (idx >= 0) copy[idx] = next;
            else copy.push(next);
            await save(copy);
          },
        },
      ]);
    };
    const render = async () => {
      let metrics = [];
      try {
        metrics = (await api("GET", "/Marti/api/inputs?excludeDataFeeds=true")).data || [];
      } catch (e) {
        console.warn("could not load the input statistics", e);
      }
      const stat = (name) => metrics.find((m) => m.id === name) || {};
      clear(box).append(
        table(
          [
            { title: "Name", render: (r) => h("b", null, r.name) },
            { title: "Protocol", render: (r) => h("span", { class: "pill" }, (r.protocol || "tls").toUpperCase()) },
            { title: "Port", key: "port" },
            {
              title: "Authentication",
              render: (r) =>
                (auths.find(
                  (a) =>
                    a[0] === (r.auth || (["tls", "ssl", "quic"].includes(r.protocol || "tls") ? "x509" : "anonymous")),
                ) || auths[0])[1],
            },
            { title: "Groups", render: (r) => ((r.filterGroups || []).length ? r.filterGroups.join(", ") : "-") },
            {
              title: "State",
              render: (r) => {
                if (r.disabled) return h("span", { class: "pill" }, "disabled");
                const m = stat(r.name);
                return m.running
                  ? h("span", null, pill("running"), " ", m.numClients || 0, " ", "clients")
                  : pill("problem");
              },
            },
            {
              title: "",
              cls: "actions",
              render: (r) => [
                btn("Edit", () => edit(list.indexOf(r))),
                btn("Delete", () =>
                  confirmAction("Delete input", "Delete the input " + r.name + "?", "Delete", () =>
                    save(list.filter((x) => x !== r)),
                  ),
                ),
              ],
            },
          ],
          list,
          "No extra inputs. The ports under Ports are always on.",
        ),
        h(
          "div",
          { class: "cluster-actions" },
          btn("Add input", () => edit(-1), "primary", "plus"),
        ),
      );
    };
    render();
    return box;
  }

  async function loadCWStatus() {
    const box = document.getElementById("cw_status");
    if (!box) return;
    try {
      const st = await api("GET", "/api/metrics/cloudwatch");
      if (!st.enabled) return clear(box);
      clear(box).append(
        st.lastError
          ? h("p", { class: "small bad" }, "Last attempt failed: ", st.lastError)
          : st.lastPush
            ? h(
                "p",
                { class: "small muted" },
                "Last sent ",
                fmtTime(st.lastPush),
                ", ",
                st.metricsSent + " values sent",
                st.region ? h("span", null, ", ", st.region) : null,
              )
            : h("p", { class: "small muted" }, "Waiting for the first send."),
      );
    } catch (e) {
      clear(box);
    }
  }

  async function loadRevStatus() {
    const box = document.getElementById("rev_status");
    if (!box) return;
    try {
      const st = await api("GET", "/api/certs/revocation");
      const rows = (st.crls || []).map((c) =>
        c.loaded
          ? h(
              "li",
              null,
              c.issuer,
              ": ",
              c.revoked + " revoked",
              c.nextUpdate ? h("span", null, ", ", "next update", " ", fmtTime(c.nextUpdate)) : null,
            )
          : h("li", null, c.file, ": ", "could not be loaded"),
      );
      clear(box).append(
        rows.length
          ? h("ul", { class: "small muted" }, rows)
          : h("p", { class: "small muted" }, "No revocation lists loaded."),
      );
    } catch (e) {
      clear(box);
    }
  }

  function parseRules(s, a, b) {
    return splitList(s)
      .map((p) => p.split("=").map((x) => Number(x.trim())))
      .filter((p) => p.length === 2 && p.every(Number.isFinite))
      .map((p) => ({ [a]: p[0], [b]: p[1] }));
  }

  function fmtRules(list, a, b) {
    return (list || []).map((r) => r[a] + "=" + r[b]).join(", ");
  }

  function fedCAPanel(cfg) {
    const box = h("div", null);
    const load = async () => {
      let certs = [];
      try {
        certs = (await api("GET", "/Marti/api/federatecertificates")).data || [];
      } catch (e) {
        console.warn("could not load the federate certificates", e);
      }
      const cas = ((cfg.federation || {}).federateCAs || []).slice();
      const norm = (fp) =>
        String(fp || "")
          .replace(/:/g, "")
          .toLowerCase();
      const conf = (fp) => cas.find((c) => norm(c.fingerprint) === norm(fp)) || {};
      const edit = (cert) => {
        const c = conf(cert.fingerprint);
        const f = h(
          "form",
          { class: "grid" },
          h("p", { class: "full small muted" }, cert.subjectDn),
          field("Name", input("ca_name", c.name || "")),
          field(
            "Inbound groups",
            input("ca_in", (c.inboundGroups || []).join(", ")),
            "Traffic from federates with this CA goes to these groups. Empty uses the federation groups.",
          ),
          field(
            "Outbound groups",
            input("ca_out", (c.outboundGroups || []).join(", ")),
            "Traffic from these groups is shared with federates with this CA.",
          ),
          field("Maximum hops", input("ca_hops", c.maxHops || "", { type: "number", min: 0, placeholder: "default" })),
          field(
            "Token sign-in",
            checkbox(
              "ca_tok",
              c.allowTokenAuth,
              "Federates with this CA may get a token and connect without mutual TLS",
            ),
          ),
          field(
            "Token valid for (days)",
            input("ca_days", c.tokenAuthDays || "", { type: "number", min: 0, placeholder: "never expires" }),
          ),
        );
        modal("Federation CA", f, [
          { label: "Cancel" },
          {
            label: "Save",
            primary: true,
            run: async () => {
              const next = cas.filter((x) => norm(x.fingerprint) !== norm(cert.fingerprint));
              next.push({
                fingerprint: norm(cert.fingerprint),
                name: val(f, "ca_name"),
                inboundGroups: splitList(val(f, "ca_in")),
                outboundGroups: splitList(val(f, "ca_out")),
                maxHops: num(f, "ca_hops"),
                allowTokenAuth: val(f, "ca_tok"),
                tokenAuthDays: num(f, "ca_days"),
              });
              await saverOf("/api/settings", cfg)({ federation: { federateCAs: next } });
              cfg.federation = (await api("GET", "/api/settings")).federation;
              toast("Saved");
              load().catch(fail);
            },
          },
        ]);
      };
      clear(box).append(
        h("h3", null, "Federation certificate authorities"),
        table(
          [
            { title: "Name", render: (r) => h("b", null, conf(r.fingerprint).name || r.subjectDn) },
            {
              title: "Fingerprint",
              render: (r) => h("span", { class: "mono small" }, String(r.fingerprint).slice(0, 23) + "..."),
            },
            { title: "Groups", render: (r) => (conf(r.fingerprint).inboundGroups || []).join(", ") || "-" },
            { title: "Token sign-in", render: (r) => (conf(r.fingerprint).allowTokenAuth ? "Yes" : "No") },
            { title: "", cls: "actions", render: (r) => btn("Edit", () => edit(r)) },
          ],
          certs,
          "No trusted federation CAs. Add their certificates above.",
        ),
      );
    };
    load().catch(fail);
    return box;
  }

  function hubGraphPanel(initial) {
    let hub = structuredClone(initial || {});
    const box = h("div", null);
    const types = [
      ["ca", "CA group"],
      ["token", "Token group"],
      ["outgoing", "Outgoing connection"],
      ["federate", "Single federate"],
    ];
    const filters = [
      ["", "Allow all messages"],
      ["allowed", "Allowed groups"],
      ["disallowed", "Disallowed groups"],
      ["both", "Allowed and disallowed groups"],
    ];
    const typeName = (t) => (types.find((x) => x[0] === t) || [t, t])[1];
    const nodeName = (id) => {
      const n = (hub.nodes || []).find((x) => x.id === id);
      return n ? n.name || n.id : id;
    };
    const save = async (next) => {
      await saverOf("/api/fedhub/policy", hub)(next);
      hub = await api("GET", "/api/fedhub/policy");
      toast("Saved");
      render().catch(fail);
    };
    const editNode = async (idx) => {
      const n = idx >= 0 ? hub.nodes[idx] : { id: "", type: "ca", name: "" };
      let certs = [];
      try {
        certs = (await api("GET", "/Marti/api/federatecertificates")).data || [];
      } catch (e) {
        console.warn("could not load the federate certificates", e);
      }
      const caOpts = [
        ["", "Choose a CA"],
        ...certs.map((c) => [String(c.fingerprint).replace(/:/g, "").toLowerCase(), c.subjectDn]),
      ];
      const f = h(
        "form",
        { class: "grid" },
        field("Type", select("hn_type", types, n.type)),
        field("Name", input("hn_name", n.name || "", { required: true })),
        field(
          "Certificate authority",
          select(
            "hn_ca",
            caOpts,
            String(n.caFingerprint || "")
              .replace(/:/g, "")
              .toLowerCase(),
          ),
          "For CA groups: federates whose certificates this CA issued.",
        ),
        field(
          "Federate",
          input("hn_fed", n.federate || "", { placeholder: "partner-a, partner-* or a certificate fingerprint" }),
          "For outgoing connections and single federates.",
        ),
        field(
          "Interconnected",
          checkbox("hn_inter", n.interconnected, "Federates with this CA share everything with each other"),
        ),
        field(
          "Token sign-in",
          checkbox("hn_tok", n.allowTokenAuth, "Federates with this CA may get a token and connect without mutual TLS"),
        ),
        field(
          "Token valid for (seconds)",
          input("hn_dur", n.tokenAuthDuration || "", { type: "number", min: -1, placeholder: "never expires" }),
        ),
      );
      modal(idx >= 0 ? "Edit node" : "Add node", f, [
        { label: "Cancel" },
        {
          label: "Save",
          primary: true,
          run: async () => {
            const next = {
              ...n,
              type: val(f, "hn_type"),
              name: val(f, "hn_name"),
              caFingerprint: val(f, "hn_ca"),
              federate: val(f, "hn_fed"),
              interconnected: val(f, "hn_inter"),
              allowTokenAuth: val(f, "hn_tok"),
              tokenAuthDuration: num(f, "hn_dur"),
            };
            const nodes = (hub.nodes || []).slice();
            if (idx >= 0) nodes[idx] = next;
            else nodes.push(next);
            await save({ ...hub, nodes });
          },
        },
      ]);
    };
    const editEdge = (idx) => {
      const e = idx >= 0 ? hub.edges[idx] : { from: "", to: "", filter: "" };
      const opts = (hub.nodes || []).map((n) => [n.id, n.name || n.id]);
      const sets = Object.keys(hub.groupSets || {});
      const f = h(
        "form",
        { class: "grid" },
        field("From", select("he_from", opts, e.from)),
        field("To", select("he_to", opts, e.to)),
        field("Filter", select("he_filter", filters, e.filter || "")),
        field("Allowed groups", input("he_allow", (e.allowedGroups || []).join(", "))),
        field("Disallowed groups", input("he_deny", (e.disallowedGroups || []).join(", "))),
        field(
          "Allowed group sets",
          input("he_allows", (e.allowedGroupSets || []).join(", "), { placeholder: sets.join(", ") }),
        ),
        field(
          "Disallowed group sets",
          input("he_denys", (e.disallowedGroupSets || []).join(", "), { placeholder: sets.join(", ") }),
        ),
        field(
          "Only these types",
          input("he_types", (e.types || []).join(", "), { placeholder: "a-f-*, b-t-f" }),
          "Optional CoT types, comma separated.",
        ),
      );
      modal(idx >= 0 ? "Edit rule" : "Add rule", f, [
        { label: "Cancel" },
        {
          label: "Save",
          primary: true,
          run: async () => {
            const next = {
              from: val(f, "he_from"),
              to: val(f, "he_to"),
              filter: val(f, "he_filter"),
              allowedGroups: splitList(val(f, "he_allow")),
              disallowedGroups: splitList(val(f, "he_deny")),
              allowedGroupSets: splitList(val(f, "he_allows")),
              disallowedGroupSets: splitList(val(f, "he_denys")),
              types: splitList(val(f, "he_types")),
            };
            const edges = (hub.edges || []).slice();
            if (idx >= 0) edges[idx] = next;
            else edges.push(next);
            await save({ ...hub, edges });
          },
        },
      ]);
    };
    const editSets = () => {
      const txt = Object.entries(hub.groupSets || {})
        .map(([k, v]) => k + ": " + v.join(", "))
        .join("\n");
      const f = h(
        "form",
        { class: "grid" },
        field("Group sets", h("textarea", { id: "hs_sets", rows: 6 }, txt), "One set per line: name: group, group"),
      );
      modal("Group sets", f, [
        { label: "Cancel" },
        {
          label: "Save",
          primary: true,
          run: async () => {
            const sets = {};
            for (const line of val(f, "hs_sets").split("\n")) {
              const i = line.indexOf(":");
              if (i > 0) sets[line.slice(0, i).trim()] = splitList(line.slice(i + 1));
            }
            await save({ ...hub, groupSets: sets });
          },
        },
      ]);
    };
    const tokens = (node) => {
      const list = h("div", null);
      const draw = () =>
        clear(list).append(
          table(
            [
              { title: "Name", key: "name" },
              { title: "Created", cls: "nowrap", render: (t) => fmtTime(t.created) },
              { title: "Expires", cls: "nowrap", render: (t) => (t.expires ? fmtTime(t.expires * 1000) : "Never") },
              {
                title: "",
                cls: "actions",
                render: (t) =>
                  btn("Revoke", async () => {
                    await api("DELETE", "/api/fedhub/nodes/" + enc(node.id) + "/tokens/" + enc(t.id));
                    node.tokens = (node.tokens || []).filter((x) => x.id !== t.id);
                    draw();
                    toast("Revoked");
                  }),
              },
            ],
            node.tokens || [],
            "No tokens yet.",
          ),
        );
      draw();
      const f = h(
        "form",
        { class: "grid" },
        field("Token name", input("ht_name", "", { placeholder: "partner-west" })),
        field("Valid for (seconds)", input("ht_exp", "", { type: "number", min: 0, placeholder: "never expires" })),
      );
      modal("Tokens for " + (node.name || node.id), h("div", null, list, f), [
        { label: "Close" },
        {
          label: "Generate token",
          primary: true,
          run: async () => {
            const r = await api("POST", "/api/fedhub/nodes/" + enc(node.id) + "/tokens", {
              name: val(f, "ht_name"),
              expiration: num(f, "ht_exp"),
            });
            node.tokens = (node.tokens || []).concat([
              { id: r.id, name: r.name, created: new Date().toISOString(), expires: r.expires },
            ]);
            draw();
            modal(
              "New token",
              h(
                "div",
                null,
                h("p", null, "Give this token to the other server's administrator. It is shown only once."),
                h("textarea", { readOnly: true, rows: 5, style: "font-size:12px" }, r.token),
                copyButton(r.token, "Copy token"),
              ),
            );
            return true;
          },
        },
      ]);
    };
    const render = async () => {
      let conns = [];
      try {
        conns = await api("GET", "/api/fedhub/connections");
      } catch (e) {
        console.warn("could not load the federation hub connections", e);
      }
      const live = (id) => conns.filter((c) => (c.nodes || []).includes(id)).length;
      const deny = checkbox("hub_deny", hub.denyUnlisted, "Refuse federates that do not match a node");
      deny
        .querySelector("input")
        .addEventListener("change", (ev) => save({ ...hub, denyUnlisted: ev.target.checked }).catch(fail));
      clear(box).append(
        h("h3", null, "Hub policy"),
        h(
          "p",
          { class: "muted" },
          "Nodes describe who connects: every federate of a CA, holders of hub tokens, an outgoing connection or one federate. Rules send traffic from one node to another, optionally only messages in certain groups. With nodes defined, the hub follows the policy; the simple rules above still apply too.",
        ),
        h("form", { class: "grid" }, field("Unlisted federates", deny)),
        table(
          [
            { title: "Node", render: (n) => h("b", null, n.name || n.id) },
            { title: "Type", render: (n) => typeName(n.type) },
            {
              title: "Matches",
              render: (n) =>
                n.type === "ca"
                  ? h("span", { class: "mono small" }, String(n.caFingerprint || "").slice(0, 16) + "...")
                  : n.type === "token"
                    ? (n.tokens || []).length + " " + "tokens"
                    : n.federate || "-",
            },
            { title: "Connected", render: (n) => (live(n.id) ? pill("running") : "-") },
            {
              title: "",
              cls: "actions",
              render: (n) => [
                n.type === "token" ? btn("Tokens", () => tokens(n)) : null,
                btn("Edit", () => editNode(hub.nodes.indexOf(n)).catch(fail)),
                btn("Delete", () =>
                  confirmAction("Delete node", "Delete " + (n.name || n.id) + " and its rules?", "Delete", () =>
                    save({
                      ...hub,
                      nodes: hub.nodes.filter((x) => x !== n),
                      edges: (hub.edges || []).filter((e) => e.from !== n.id && e.to !== n.id),
                    }),
                  ),
                ),
              ],
            },
          ],
          hub.nodes || [],
          "No nodes yet.",
        ),
        table(
          [
            { title: "From", render: (e) => h("b", null, nodeName(e.from)) },
            { title: "To", render: (e) => h("b", null, nodeName(e.to)) },
            { title: "Filter", render: (e) => (filters.find((x) => x[0] === (e.filter || "")) || filters[0])[1] },
            {
              title: "Groups",
              render: (e) => [...(e.allowedGroups || []), ...(e.allowedGroupSets || [])].join(", ") || "-",
            },
            {
              title: "",
              cls: "actions",
              render: (e) => [
                btn("Edit", () => editEdge(hub.edges.indexOf(e))),
                btn("Delete", () => save({ ...hub, edges: hub.edges.filter((x) => x !== e) }).catch(fail)),
              ],
            },
          ],
          hub.edges || [],
          "No policy rules yet.",
        ),
        h(
          "div",
          { class: "cluster-actions" },
          btn("Add node", () => editNode(-1).catch(fail), "primary", "plus"),
          (hub.nodes || []).length ? btn("Add rule", () => editEdge(-1), "", "plus") : null,
          btn("Group sets", editSets),
        ),
      );
    };
    render().catch(fail);
    return box;
  }

  const SETTINGS_SECTIONS = [
    { id: "general", title: "General", keys: "name address dns bind listen map tiles log level" },
    {
      id: "access",
      title: "Access and groups",
      keys: "anonymous unsigned default group strict channels protobuf replay",
    },
    { id: "ports", title: "Ports", keys: "tcp ssl tls udp http https enrollment websocket" },
    { id: "inputs", title: "Inputs", keys: "input listener quic tls tcp udp multicast port protocol" },
    { id: "mesh", title: "Mesh and alerts", keys: "multicast sa emergency repeater ttl" },
    { id: "filters", title: "Message filters", keys: "filter drop block strip scrub remove detail type" },
    {
      id: "missions",
      title: "Missions",
      keys: "mission policy create delete owner groups broadcast map items data sync",
    },
    { id: "meshtastic", title: "Meshtastic", keys: "lora mqtt broker radio" },
    { id: "feeds", title: "Data feeds", keys: "ads-b adsb aircraft ais ships aishub" },
    { id: "video", title: "Video server", keys: "rtsp rtsps rtp hls streaming camera drone uas" },
    { id: "voice", title: "Voice", keys: "mumble mumla murmur radio push to talk ptt" },
    { id: "calls", title: "Calls", keys: "video calls webrtc turn stun relay conference" },
    { id: "telegram", title: "Telegram", keys: "telegram bot chat group alerts messaging" },
    { id: "locate", title: "Locate", keys: "location sharing search rescue lost person link" },
    { id: "letsencrypt", title: "Let's Encrypt", keys: "acme certificate https browser trusted domain ssl tls" },
    {
      id: "email",
      title: "Email and accounts",
      keys: "smtp mail registration sign up password reset two factor 2fa domains",
    },
    { id: "directory", title: "Directory sign-in", keys: "ldap active directory ad nested groups" },
    {
      id: "signon",
      title: "Single sign-on",
      keys: "oauth oidc openid connect keycloak entra azure okta sso jwt token",
    },
    { id: "certs", title: "Certificates", keys: "organization validity p12 password crl ocsp revocation revoked" },
    {
      id: "websec",
      title: "Web and security",
      keys: "cors hsts tls version cipher headers session audit access log json dashboard",
    },
    {
      id: "storage",
      title: "Storage and limits",
      keys: "retention history days limits clients upload rate limit throttle flood archive geochat packages schedule cron",
    },
    { id: "qos", title: "Quality of service", keys: "qos delivery reporting rate dos flood clients" },
    { id: "updates", title: "Updates", keys: "update upgrade version release automatic" },
    { id: "monitoring", title: "Monitoring", keys: "metrics prometheus grafana monitoring alerting" },
    { id: "maintenance", title: "Maintenance", keys: "restart renew backup" },
    { id: "advanced", title: "Advanced (JSON)", keys: "config.json raw" },
  ];

  async function loadLEStatus() {
    const box = document.getElementById("le_status");
    if (!box) return;
    try {
      const st = await api("GET", "/api/letsencrypt");
      const parts = [];
      if (st.expires)
        parts.push(
          "Certificate for " +
            (st.names || []).join(", ") +
            " from " +
            st.issuer +
            ", valid until " +
            fmtTime(st.expires) +
            ".",
        );
      else parts.push("No certificate yet.");
      if (st.running) parts.push("Requesting a certificate now.");
      if (st.error) parts.push("Last attempt failed: " + st.error);
      appendPresent(
        clear(box),
        h("p", { class: "small" + (st.error ? " bad" : " muted") }, parts.map(TR).join(" ")),
        st.enabled
          ? btn(
              "Request now",
              async () => {
                await api("POST", "/api/letsencrypt").catch(fail);
                toast("Requested");
                setTimeout(loadLEStatus, CERTIFICATE_RELOAD_MS);
              },
              "small",
            )
          : null,
      );
    } catch (e) {
      clear(box);
    }
  }

  async function loadUpdStatus(check) {
    const box = document.getElementById("upd_status");
    if (!box) return;
    try {
      const st = await api(check ? "POST" : "GET", check ? "/api/update/check" : "/api/update");
      const parts = ["This server runs version " + st.current + "."];
      if (st.latest)
        parts.push(
          st.available
            ? "Version " + st.latest + " is available."
            : "It is up to date (newest release " + st.latest + ").",
        );
      if (st.error) parts.push("Last check failed: " + st.error);
      if (st.blocked) parts.push(st.blocked.charAt(0).toUpperCase() + st.blocked.slice(1) + ".");
      appendPresent(
        clear(box),
        h("p", { class: "small" + (st.error ? " bad" : " muted") }, parts.map(TR).join(" ")),
        btn("Check now", () => loadUpdStatus(true).catch(fail), "small"),
        st.available && !st.blocked
          ? btn(
              "Install " + st.latest + " now",
              () =>
                confirmAction(
                  "Install update",
                  "Install version " + st.latest + "? The server restarts and devices reconnect by themselves.",
                  "Install",
                  async () => {
                    await api("POST", "/api/update/install");
                    toast("Installed. Restarting...");
                  },
                ),
              "small primary",
            )
          : null,
      );
    } catch (e) {
      clear(box);
    }
  }

  async function loadTGStatus() {
    const box = document.getElementById("tg_status");
    if (!box) return;
    try {
      const st = await api("GET", "/api/telegram");
      if (!st.enabled) return clear(box);
      const counts = (st.received || 0) + " received, " + (st.sent || 0) + " sent.";
      let text = "Not running. Save and restart to start it.";
      if (st.error) text = "Last error: " + st.error;
      else if (st.running && st.bot) text = "Connected as @" + st.bot + ". " + counts;
      else if (st.running) text = "Connected. " + counts;
      appendPresent(
        clear(box),
        h("p", { class: "small" + (st.error ? " bad" : " muted") }, text),
        st.running
          ? btn(
              "Send a test message",
              async () => {
                try {
                  await api("POST", "/api/telegram");
                  toast("Sent");
                } catch (e) {
                  fail(e);
                }
                loadTGStatus();
              },
              "small",
            )
          : null,
      );
    } catch (e) {
      clear(box);
    }
  }

  async function loadJobs() {
    const box = document.getElementById("jobs_box");
    if (!box) return;
    let jobs = [];
    try {
      jobs = await api("GET", "/api/jobs");
    } catch (e) {
      return;
    }
    const act = (j, a) => async () => {
      try {
        await api("POST", "/api/jobs/" + enc(j.id) + "/" + a);
        toast({ run: "Started", pause: "Paused" }[a] || "Resumed");
      } catch (e) {
        fail(e);
      }
      setTimeout(loadJobs, a === "run" ? JOB_RELOAD_MS.started : JOB_RELOAD_MS.other);
    };
    clear(box).append(
      table(
        [
          { title: "Job", render: (r) => h("b", null, r.name) },
          { title: "Runs", render: (r) => r.every },
          {
            title: "Last run",
            render: (r) =>
              r.runs
                ? TR(fmtAgo(r.lastRun)) +
                  " (" +
                  (r.durationMs < 1000 ? Math.round(r.durationMs) + " ms" : (r.durationMs / 1000).toFixed(1) + " s") +
                  ")"
                : "-",
          },
          {
            title: "State",
            render: (r) => {
              if (r.error) return h("div", null, pill("problem", "error"), h("div", { class: "small muted" }, r.error));
              if (r.running) return pill("running", "running");
              if (r.paused) return pill("stopped", "paused");
              return pill("ok", "ok");
            },
          },
          {
            title: "",
            cls: "actions",
            render: (r) => [
              btn("Run now", act(r, "run"), "small"),
              r.paused ? btn("Resume", act(r, "resume"), "small") : btn("Pause", act(r, "pause"), "small"),
            ],
          },
        ],
        jobs,
        "No background jobs.",
      ),
    );
  }

  async function pageSettings(main, params) {
    setTimeout(loadLEStatus, 200);
    setTimeout(loadTGStatus, 200);
    setTimeout(loadRevStatus, 300);
    setTimeout(loadCWStatus, 300);
    setTimeout(() => loadUpdStatus(false), 200);
    setTimeout(loadJobs, JOB_RELOAD_MS.quick);
    const cfg = await api("GET", "/api/settings");
    pageHead(
      main,
      "Settings",
      "Changes to ports, the listen address, mesh or federation take effect after a restart, which is offered when you save.",
    );
    const ports = cfg.ports,
      mesh = cfg.mesh,
      certs = cfg.certificates,
      retention = cfg.retention,
      limits = cfg.limits,
      rateLimits = cfg.rateLimits || {},
      metrics = cfg.metrics || {},
      updates = cfg.updates || {},
      filters = cfg.filters || {},
      vbm = cfg.vbm || {},
      calls = cfg.calls || {},
      externalCa = (cfg.certificates && cfg.certificates.external) || {};
    const adsb = (cfg.feeds && cfg.feeds.adsb) || {},
      ais = (cfg.feeds && cfg.feeds.ais) || {},
      ldap = cfg.ldap || {},
      meshtastic = cfg.meshtastic || {},
      videoServer = cfg.videoServer || {},
      voice = cfg.voice || {},
      locate = cfg.locate || {},
      email = cfg.email || {},
      letsEncrypt = cfg.letsEncrypt || {},
      telegram = cfg.telegram || {};
    const oauth = cfg.oauth || {},
      web = cfg.web || {},
      qos = cfg.qos || {},
      missionPolicy = cfg.missionPolicy || {},
      revocation = (certs && certs.revocation) || {},
      missionArchive = (retention && retention.missionArchive) || {};
    const numberInput = (id, v) => input(id, v, { type: "number", min: 0 });
    const subhead = (title) => h("h3", { class: "full", style: "margin-top:12px" }, title);
    const content = {
      general: [
        "The basics devices and people see.",
        field("Server name", input("name", cfg.name), "Shown in TAK clients and connection packages."),
        field(
          "Public address",
          input("address", cfg.address),
          "Address devices use. Used in QR codes, packages and the server certificate.",
        ),
        field(
          "Other names",
          input("extra", (cfg.extraNames || []).join(", ")),
          "More DNS names or IP addresses for the server certificate, comma separated.",
        ),
        field(
          "Listen on",
          input("bind", cfg.bind, { placeholder: "all addresses" }),
          "Leave empty to accept connections on every network interface.",
        ),
        field(
          "Map tiles",
          input("tile", cfg.tileUrl),
          "Tile URL with {z}, {x} and {y}. Point it at a local tile server for networks without internet.",
        ),
        field(
          "Maps for devices",
          checkbox("mapsources", cfg.mapSources, "Add Google and Esri maps to connection packages"),
          "The maps appear in the imagery list of ATAK and WinTAK. Devices load them from Google and Esri, so they need internet.",
        ),
        field(
          "Log level",
          select(
            "loglevel",
            [
              ["debug", "Debug (everything)"],
              ["info", "Info"],
              ["warn", "Warnings and errors"],
              ["error", "Errors only"],
            ],
            cfg.logLevel,
          ),
        ),
      ],
      access: [
        "Who can connect and who sees whose traffic.",
        field(
          "Unsigned clients",
          checkbox("anon", cfg.allowAnonymous, "Allow plain TCP, UDP and anonymous connections"),
        ),
        field("Default group", input("anongroup", cfg.anonymousGroup), "Group for connections without an account."),
        field("Strict groups", checkbox("strict", cfg.strictGroups, "Never deliver traffic outside a client's groups")),
        field("Channels", checkbox("channels", cfg.channels, "Let devices choose their active groups")),
        field("TAK protocol", checkbox("proto", cfg.protobuf, "Offer TAK Protocol version 1 (protobuf) to clients")),
        field(
          "Replay to new clients",
          select(
            "replay",
            [
              ["all", "All current items"],
              ["sa", "Positions only"],
              ["none", "Nothing"],
            ],
            cfg.replay,
          ),
          "What a device receives when it connects.",
        ),
      ],
      ports: [
        "Set a port to 0 to turn that service off.",
        field("TAK SSL (TLS)", numberInput("p_tls", ports.tls)),
        field("TAK TCP", numberInput("p_tcp", ports.tcp)),
        field("TAK TCP second port", numberInput("p_tcpalt", ports.tcpAlt)),
        field("UDP", numberInput("p_udp", ports.udp)),
        field("Certificate enrollment", numberInput("p_enroll", ports.enroll)),
        field("HTTPS", numberInput("p_https", ports.https)),
        field("HTTP", numberInput("p_http", ports.http)),
        field("WebSocket", numberInput("p_ws", ports.websocket)),
        field("FreeTAKServer API", numberInput("p_api", ports.api)),
      ],
      inputs: [
        "More listeners, like the inputs of TAK Server: extra streaming ports with their own groups and sign-in, QUIC for newer ATAK versions, and UDP or multicast.",
        inputsEditor(cfg.inputs || []),
      ],
      missions: [
        "Rules for creating and changing missions (data sync).",
        field(
          "Who can create missions",
          input("mp_regex", missionPolicy.createGroupsRegex || "", { placeholder: "everyone" }),
          "A regular expression. Only members of a matching group can create missions. Empty lets everyone create them.",
        ),
        field(
          "Deleting",
          checkbox(
            "mp_owner",
            missionPolicy.deleteRequiresOwner,
            "Only a mission's owner or an administrator can delete it",
          ),
        ),
        field(
          "Changing groups",
          checkbox(
            "mp_groups",
            missionPolicy.allowGroupChange,
            "Let a mission's groups be changed after it is created",
          ),
        ),
        field(
          "Adding map items",
          checkbox("mp_uid", missionPolicy.strictUidMembership, "Only subscribers can add map items to a mission"),
        ),
        field(
          "Sharing map items",
          checkbox(
            "mp_bcast",
            missionPolicy.disableBroadcastMapItems,
            "Share map items from devices only through missions, not with everyone",
          ),
        ),
      ],
      signon: [
        "Let people sign in with an OpenID Connect provider such as Keycloak, Microsoft Entra ID or Okta, and accept the provider's tokens from TAK clients and the API.",
        field("Enabled", checkbox("oa_on", oauth.enabled, "Accept sign-in through the provider")),
        field(
          "Sign-in button",
          checkbox("oa_btn", oauth.loginButton, "Show a sign-in button on the dashboard sign-in page"),
        ),
        field("Button label", input("oa_name", oauth.name || "", { placeholder: "Keycloak" })),
        field(
          "Issuer",
          input("oa_iss", oauth.issuer || "", { placeholder: "https://sso.example.org/realms/tak" }),
          "The other settings are read from the issuer's discovery document.",
        ),
        field(
          "Discovery URL",
          input("oa_disc", oauth.discoveryUrl || ""),
          "Optional. Defaults to the issuer's /.well-known/openid-configuration.",
        ),
        field("Authorization endpoint", input("oa_auth", oauth.authEndpoint || ""), "Only needed without discovery."),
        field("Token endpoint", input("oa_tokep", oauth.tokenEndpoint || ""), "Only needed without discovery."),
        field("Key set URL", input("oa_jwks", oauth.jwksUrl || ""), "Only needed without discovery."),
        field("Client ID", input("oa_cid", oauth.clientId || "")),
        field(
          "Client secret",
          input("oa_csec", oauth.clientSecret || "", { type: "password", autocomplete: "new-password" }),
        ),
        field(
          "Redirect URL",
          input("oa_redir", oauth.redirectUri || "", { placeholder: location.origin + "/login/redirect" }),
          "Register this URL with the provider. Empty uses the address the request came to.",
        ),
        field("Scope", input("oa_scope", oauth.scope || "", { placeholder: "openid profile email" })),
        field(
          "Audience",
          input("oa_aud", oauth.audience || ""),
          "Tokens must be issued for this audience. Empty accepts tokens issued for the client ID.",
        ),
        field("User name claim", input("oa_ucl", oauth.usernameClaim || "", { placeholder: "preferred_username" })),
        field("Groups claim", input("oa_gcl", oauth.groupsClaim || "", { placeholder: "groups" })),
        field("Callsign claim", input("oa_ccl", oauth.callsignClaim || "")),
        field(
          "Group prefix",
          input("oa_gpre", oauth.groupPrefix || ""),
          "Only groups starting with this become TAK groups, with the prefix removed.",
        ),
        field(
          "Group name pattern",
          input("oa_grx", oauth.groupNameRegex || ""),
          "Optional regular expression that group names must match.",
        ),
        field("Administrator group", input("oa_admin", oauth.adminGroup || "")),
        field("Administrator claim", input("oa_acn", oauth.adminClaimName || "", { placeholder: "roles" })),
        field("Administrator claim value", input("oa_acv", oauth.adminClaimValue || "", { placeholder: "tak-admin" })),
        field(
          "Default group",
          checkbox("oa_anon", oauth.addAnonymous, "Also put people who sign in this way in the default group"),
        ),
        field(
          "Signing keys",
          h(
            "textarea",
            { id: "oa_keys", rows: 3, style: "font-size:12px", placeholder: "-----BEGIN PUBLIC KEY-----" },
            (oauth.publicKeys || []).join("\n"),
          ),
          "Optional PEM public keys, for providers without a key set URL.",
        ),
        field(
          "Trusted CA file",
          input("oa_trust", oauth.trustFile || ""),
          "Path on this server to the provider's CA certificate (PEM), if it uses a private CA.",
        ),
        field(
          "Skip certificate check",
          checkbox("oa_ins", oauth.insecure, "Do not verify the provider's HTTPS certificate"),
        ),
      ],
      websec: [
        "Web server, TLS and logging options.",
        field(
          "Minimum TLS version",
          select(
            "wb_tls",
            [
              ["", "TLS 1.2 (default)"],
              ["1.3", "TLS 1.3"],
            ],
            web.tlsMinVersion || "",
          ),
          "For TAK streaming, the dashboard and the API.",
        ),
        field(
          "TLS 1.2 cipher suites",
          input("wb_ciphers", (web.tlsCiphers || []).join(", "), { placeholder: "default" }),
          "Cipher suite names, comma separated, for example TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384.",
        ),
        field("HSTS", checkbox("wb_hsts", web.hsts, "Tell browsers to always use HTTPS for this server")),
        field(
          "Allowed origins (CORS)",
          input("wb_cors", (web.corsOrigins || []).join(", "), { placeholder: "https://webtak.example.org" }),
          "Web apps on these origins may call the API, comma separated. * allows any.",
        ),
        field("CORS credentials", checkbox("wb_corsc", web.corsCredentials, "Let those origins send cookies")),
        field(
          "Extra headers",
          h(
            "textarea",
            { id: "wb_headers", rows: 3, style: "font-size:12px", placeholder: "X-Frame-Options: DENY" },
            (web.customHeaders || []).join("\n"),
          ),
          "One header per line, added to every web response.",
        ),
        field("Largest request header (KB)", numberInput("wb_hdr", web.maxHttpHeaderKb || ""), "Empty means 1024 KB."),
        field(
          "Session length (minutes)",
          numberInput("wb_sess", web.sessionMinutes || ""),
          "How long a dashboard sign-in lasts. Empty keeps the default.",
        ),
        field("Logs as JSON", checkbox("wb_json", web.jsonLogs, "Write the server log as JSON lines")),
        field("Access log", checkbox("wb_access", web.accessLog, "Log every web request")),
        field("Audit log", checkbox("wb_audit", web.auditLog, "Log every change made through the API")),
        field(
          "Dashboard",
          checkbox("wb_nodash", web.disableDashboard, "Turn the dashboard off; the API and TAK services keep running"),
          "Turn it back on in the config file or with the command line.",
        ),
        field(
          "Web content folder",
          input("wb_cdir", web.contentDir || "", { placeholder: "webcontent" }),
          "Files in this folder are served from the web root, for example WebTAK or your own pages. A relative path is inside the data folder.",
        ),
        field(
          "Protected folders",
          h(
            "textarea",
            { id: "wb_cacc", rows: 3, style: "font-size:12px", placeholder: "/secure: Red, Blue\n/members" },
            (web.contentAccess || [])
              .map((a) => a.folder + ((a.groups || []).length ? ": " + a.groups.join(", ") : ""))
              .join("\n"),
          ),
          "One folder per line. Only signed-in people can open it, and only members of the groups after the colon when there are any.",
        ),
      ],
      qos: [
        "Slow down position reports when many devices are connected, like the quality of service rules of TAK Server. Each rule is clients=value, and the rule with the highest client count at or below the number of connected devices applies.",
        field(
          "Delivery limits",
          checkbox(
            "qos_del",
            qos.deliveryEnabled,
            "Limit how often each device receives position reports from the same sender",
          ),
        ),
        field(
          "Delivery rules",
          input("qos_delr", fmtRules(qos.deliveryRules, "clientThresholdCount", "reportingRateLimitSeconds"), {
            placeholder: "500=1, 1000=2, 2000=5",
          }),
          "clients=seconds between reports.",
        ),
        field(
          "Read limits",
          checkbox("qos_read", qos.readEnabled, "Limit how often each device's position reports are accepted"),
        ),
        field(
          "Read rules",
          input("qos_readr", fmtRules(qos.readRules, "clientThresholdCount", "reportingRateLimitSeconds"), {
            placeholder: "500=1, 1000=2",
          }),
          "clients=seconds between accepted reports.",
        ),
        field("Flood protection", checkbox("qos_dos", qos.dosEnabled, "Drop messages from devices that send too many")),
        field(
          "Interval (seconds)",
          numberInput("qos_dosi", qos.dosIntervalSeconds || ""),
          "Messages are counted over this interval.",
        ),
        field(
          "Flood rules",
          input("qos_dosr", fmtRules(qos.dosRules, "clientThresholdCount", "messageLimitPerInterval"), {
            placeholder: "0=1000, 1000=500",
          }),
          "clients=messages allowed per interval.",
        ),
      ],
      filters: [
        "Rules applied to every message from devices, feeds and server links before it is shared. To limit a server link to a map area, edit the link under Server links.",
        field(
          "Drop these message types",
          input("flt_drop", (filters.dropTypes || []).join(", "), { placeholder: "b-m-p-s-p-i, a-u-*" }),
          "CoT types, comma separated. End with * to match a prefix. Control messages and deletions always pass.",
        ),
        field(
          "Remove these detail elements",
          input("flt_strip", (filters.stripDetails || []).join(", "), { placeholder: "takv, uid" }),
          "Detail element names removed before sharing, for example takv to hide device versions.",
        ),
        field(
          "Out-of-date messages",
          checkbox("flt_stale", filters.ignoreStaleMessages, "Drop messages that are already stale when they arrive"),
        ),
        field(
          "Message checks",
          checkbox("flt_valid", filters.validateXml, "Drop messages that lack what CoT requires"),
          "Version, uid, type, how, time, start and stale, and a point inside valid ranges.",
        ),
        field(
          "Device identity",
          checkbox(
            "flt_uid",
            filters.validateClientUid,
            "Disconnect devices whose position report uses another uid than their certificate was enrolled for",
          ),
          "Stops one device's certificate from being used to impersonate another device.",
        ),
        subhead("Restricted sharing"),
        field(
          "Restricted sharing",
          checkbox("vbm_on", vbm.vbmEnabled, "Turn on the rules below (TAK VBM mode)"),
          "Devices still share through missions and server links.",
        ),
        field(
          "Positions",
          checkbox("vbm_sa", vbm.saDisabled, "Do not share device positions directly between devices"),
        ),
        field("Chat", checkbox("vbm_chat", vbm.chatDisabled, "Do not share chat directly between devices")),
        field(
          "Classification banner",
          input("vbm_class", vbm.networkClassification || "", { placeholder: "for example UNCLASSIFIED" }),
          "Shown at the top of the dashboard and returned to TAK clients that ask for it. Empty shows no banner.",
        ),
        field(
          "Common operating picture missions",
          input("vbm_tool", vbm.copTool || "", { placeholder: "vbm" }),
          "Missions with this tool are listed as COP views.",
        ),
      ],
      mesh: [
        "Multicast situational awareness for radios and devices on the same network, and the emergency repeater.",
        subhead("Multicast mesh"),
        field("Receive", checkbox("mesh", mesh.enabled, "Listen to multicast situational awareness")),
        field("Send", checkbox("meshsend", mesh.send, "Repeat server traffic to multicast")),
        field(
          "Groups",
          input("meshgroups", (mesh.groups || []).join(", ")),
          "Multicast addresses as address:port, comma separated.",
        ),
        field("Interface", input("meshif", mesh.interface, { placeholder: "all" })),
        field("TTL", numberInput("meshttl", mesh.ttl)),
        subhead("Emergency repeater"),
        field("Repeat alerts", checkbox("rep", cfg.repeater.enabled, "Resend active emergencies to everyone")),
        field("Every (seconds)", numberInput("repint", cfg.repeater.intervalSec)),
        subhead("Repeated objects"),
        repeatedList(),
      ],
      meshtastic: [
        "Bridge Meshtastic LoRa radios and TAK in both directions through MQTT.",
        field("Enabled", checkbox("mt_on", meshtastic.enabled, "Bridge Meshtastic nodes and TAK")),
        field(
          "Built-in MQTT port",
          numberInput("mt_port", meshtastic.brokerPort),
          "Point each gateway node's MQTT setting at this server and port. 0 turns the built-in broker off.",
        ),
        field(
          "Open broker",
          checkbox(
            "mt_anon",
            meshtastic.brokerAnonymous,
            "Accept nodes without a user name and password on this server",
          ),
        ),
        field(
          "Upstream broker",
          input("mt_up", meshtastic.upstream, { placeholder: "mqtt://user:password@mqtt.example.org:1883" }),
          "Optional. Also exchange traffic through another MQTT broker.",
        ),
        field(
          "Topic root",
          input("mt_root", meshtastic.root),
          "Must match the nodes' MQTT root topic, for example msh/US or msh/EU_868.",
        ),
        field("Channels", input("mt_ch", (meshtastic.channels || []).map((c) => c.name + "=" + c.key).join(", ")), [
          "name=key pairs. The default channel is LongFast=AQ==. ",
          btn(
            "Add a channel with a new key",
            () => {
              const el = document.getElementById("mt_ch");
              const b = new Uint8Array(32);
              crypto.getRandomValues(b);
              const key = btoa(String.fromCharCode(...b));
              const names = el.value.split(",").map((x) => x.split("=")[0].trim());
              let i = 1;
              while (names.includes("Private" + (i > 1 ? i : ""))) i++;
              el.value = (el.value.trim() ? el.value.trim() + ", " : "") + "Private" + (i > 1 ? i : "") + "=" + key;
              el.dispatchEvent(new Event("input", { bubbles: true }));
              toast("Added. Use the same name and key on the radios.");
            },
            "small",
          ),
        ]),
        field(
          "Send TAK traffic to the mesh",
          checkbox(
            "mt_down",
            meshtastic.downlink,
            "Positions and All Chat Rooms messages (nodes need downlink enabled)",
          ),
        ),
        field("Downlink channel", input("mt_dch", meshtastic.downlinkChannel, { placeholder: "first channel" })),
        field(
          "Seconds between positions",
          numberInput("mt_int", meshtastic.intervalSec),
          "Per TAK user, to protect the mesh's airtime.",
        ),
        field(
          "Group",
          input("mt_group", meshtastic.group, { placeholder: "everyone" }),
          "Mesh traffic goes to this group, and only its traffic goes to the mesh. Empty means everyone.",
        ),
      ],
      video: [
        "The built-in video server. Cameras, drones, ATAK and ffmpeg publish to it over RTSP, TAK clients play from it, and the dashboard plays H.264 streams in the browser.",
        field("Enabled", checkbox("vs_on", videoServer.enabled, "Run the video server")),
        field(
          "RTSP port",
          numberInput("vs_rtsp", videoServer.rtspPort),
          "Publish and play at rtsp://ADDRESS:PORT/live/NAME.",
        ),
        field(
          "RTSPS port",
          numberInput("vs_rtsps", videoServer.rtspsPort),
          "Encrypted RTSP with this server's certificate. 0 turns it off.",
        ),
        field(
          "RTMP port",
          numberInput("vs_rtmp", videoServer.rtmpPort),
          "For drone apps, OBS and encoders that only send RTMP: rtmp://ADDRESS:PORT/live/NAME?user=USER&pass=PASSWORD. 0 turns it off.",
        ),
        field(
          "RTP port",
          numberInput("vs_rtp", videoServer.rtpPort),
          "UDP transport uses this even port and the next one. 0 allows TCP only.",
        ),
        field("Viewing", checkbox("vs_ar", videoServer.publicViewing, "Anyone can watch without signing in")),
        field("Publishing", checkbox("vs_ap", videoServer.anonymousPublish, "Anyone can publish without signing in")),
        field("Maximum streams", numberInput("vs_max", videoServer.maxStreams), "0 means no limit."),
        field("Recording", checkbox("vs_rec", videoServer.record, "Record every stream")),
        field(
          "Record these paths",
          input("vs_recp", (videoServer.recordPaths || []).join(", "), { placeholder: "live/uas, cameras" }),
          "Streams at or under these paths are always recorded. Comma separated.",
        ),
        field(
          "Minutes per file",
          numberInput("vs_recm", videoServer.recordMinutes),
          "Long recordings are split into files of this length.",
        ),
        field("Keep recordings for (days)", numberInput("vs_recd", videoServer.recordDays), "0 keeps them forever."),
        field(
          "Drone telemetry",
          checkbox("vs_uas", !videoServer.hideUAS, "Show drones from video telemetry on the map"),
          "Reads MISB 0601 KLV in the video and shows the drone, where its camera points and the ground it sees.",
        ),
      ],
      telegram: [
        "Connect a Telegram group with TAK. Create a bot with @BotFather, add it to the group, and send /start there. The group's ID is shown by bots such as @getidsbot, and starts with -100 for groups.",
        field("Enabled", checkbox("tg_on", telegram.enabled, "Bridge a Telegram group and TAK")),
        field(
          "Bot token",
          input("tg_token", telegram.token || "", {
            type: "password",
            autocomplete: "off",
            placeholder: "123456:ABC...",
          }),
        ),
        field(
          "Chat ID",
          input("tg_chat", telegram.chatId || "", { placeholder: "-1001234567890" }),
          "Only messages from this chat are accepted.",
        ),
        field(
          "Share",
          h(
            "div",
            null,
            checkbox("tg_msg", telegram.chat !== false, "Chat in both directions with All Chat Rooms"),
            h("br"),
            checkbox("tg_alert", telegram.alerts !== false, "Send emergencies to Telegram"),
            h("br"),
            checkbox("tg_loc", telegram.locations !== false, "Show locations shared in Telegram on the map"),
          ),
        ),
        field(
          "Group",
          input("tg_group", telegram.group || "", { placeholder: "everyone" }),
          "Telegram traffic goes to this group, and only its traffic goes to Telegram. Empty means everyone.",
        ),
        h("div", { class: "full", id: "tg_status" }),
      ],
      letsencrypt: [
        "A free certificate browsers and phones trust, used on the dashboard and enrollment port when it is opened by name. TAK streaming keeps this server's own certificate authority. Each name must point at this server and port 80 must be reachable from the internet.",
        field("Enabled", checkbox("le_on", letsEncrypt.enabled, "Get and renew a certificate from Let's Encrypt")),
        field(
          "Domain names",
          input("le_dom", (letsEncrypt.domains || []).join(", "), { placeholder: "tak.example.org" }),
          "Comma separated.",
        ),
        field(
          "Email",
          input("le_mail", letsEncrypt.email || "", { type: "email" }),
          "Let's Encrypt writes here before a certificate expires.",
        ),
        field(
          "Challenge port",
          numberInput("le_port", letsEncrypt.challengePort || ""),
          "Port 80 unless a router forwards another port to it.",
        ),
        h("div", { class: "full", id: "le_status" }, "Checking..."),
      ],
      email: [
        "Email lets people reset forgotten passwords, receive sign-in codes and, if you allow it, create their own accounts.",
        field("Enabled", checkbox("em_on", email.enabled, "Send email")),
        field("Mail server", input("em_host", email.host || "", { placeholder: "smtp.example.org" })),
        field("Port", numberInput("em_port", email.port || ""), "587 for STARTTLS, 465 for TLS."),
        field(
          "Security",
          select(
            "em_sec",
            [
              ["starttls", "STARTTLS"],
              ["tls", "TLS"],
              ["none", "None (trusted networks only)"],
            ],
            email.security || "starttls",
          ),
        ),
        field("User name", input("em_user", email.username || "", { autocomplete: "off" })),
        field("Password", input("em_pw", email.password || "", { type: "password", autocomplete: "new-password" })),
        field("From", input("em_from", email.from || "", { placeholder: "TAK Server <tak@example.org>" })),
        field(
          "Dashboard address",
          input("em_url", email.publicUrl || "", { placeholder: location.origin }),
          "Used in links in emails. Empty uses the address the request came to.",
        ),
        field(
          "Self-registration",
          checkbox("em_reg", email.allowRegistration, "Let people create accounts by confirming an email address"),
        ),
        field("Approval", checkbox("em_appr", email.approveRegistrations, "An administrator approves new accounts")),
        field(
          "Allowed domains",
          input("em_allow", (email.allowedDomains || []).join(", "), { placeholder: "any" }),
          "Only these can register, for example example.org or .mil. Empty allows any.",
        ),
        field("Blocked domains", input("em_block", (email.blockedDomains || []).join(", "))),
        field(
          "Groups for new accounts",
          input("em_groups", (email.registrationGroups || []).join(", "), { placeholder: "default group" }),
        ),
        field(
          "Registration whitelist",
          h(
            "textarea",
            {
              id: "em_wl",
              rows: 4,
              style: "font-size:12px",
              placeholder: "partner.org private groups=Shared\nagency.gov token=CODE group=Agency",
            },
            fmtWhitelist(email.whitelist),
          ),
          "Like the whitelist of TAK Server: one email domain per line (* for any). token= only lets people with that registration code use the line, group= and groups= set the new account's groups, and private gives the domain a group of its own. With lines here, only listed domains can register.",
        ),
        h(
          "div",
          { class: "full" },
          btn("Send a test email", async () => {
            const tf = h(
              "form",
              { class: "grid" },
              field("Send to", input("em_to", "", { type: "email", required: true })),
            );
            modal("Test email", tf, [
              { label: "Cancel" },
              {
                label: "Send",
                primary: true,
                run: async () => {
                  await api("POST", "/api/settings/email/test", { to: tf.querySelector("#em_to").value });
                  toast("Sent. Save the settings first if you changed them.");
                },
              },
            ]);
          }),
        ),
      ],
      locate: [
        h(
          "span",
          null,
          "A web page where anyone you send the link to can share their position onto the map, for search and rescue or people without a TAK client. The page is ",
          h("a", { href: "/locate", target: "_blank", rel: "noopener" }, location.origin + "/locate"),
          ".",
        ),
        field("Enabled", checkbox("lo_on", locate.enabled, "Turn on the locate page and API")),
        field("Without signing in", checkbox("lo_pub", locate.public, "Anyone with the link can send a location")),
        field(
          "Group",
          input("lo_group", locate.group || "", { placeholder: "everyone" }),
          "Locations go to this group. Empty sends them to everyone.",
        ),
        field(
          "Mission",
          input("lo_mis", locate.mission || "", { placeholder: "none" }),
          "Also add every location to this mission.",
        ),
        field(
          "Marker type",
          input("lo_type", locate.cotType || "", { placeholder: "a-f-G" }),
          "CoT type of the marker.",
        ),
      ],
      voice: [
        "The built-in voice server. Mumble, Mumla and the TAK voice plugins connect with TAK user names and passwords, and each group is a channel its members can join.",
        field("Enabled", checkbox("vo_on", voice.enabled, "Run the voice server")),
        field("Port", numberInput("vo_port", voice.port), "TCP and UDP. Mumble's standard port is 64738."),
        field(
          "Guests",
          checkbox("vo_anon", voice.anonymous, "Allow people without an account to join the root channel"),
        ),
        field("Maximum users", numberInput("vo_max", voice.maxUsers)),
        field("Welcome message", input("vo_welcome", voice.welcome || "")),
      ],
      feeds: [
        "Live aircraft and ships shown on every device's map.",
        subhead("ADS-B aircraft"),
        field("Enabled", checkbox("fa_on", adsb.enabled, "Show aircraft from an ADS-B exchange")),
        field("Center latitude", input("fa_lat", adsb.lat)),
        field("Center longitude", input("fa_lon", adsb.lon)),
        field("Radius (nautical miles)", numberInput("fa_rad", adsb.radiusNm)),
        field("Update every (seconds)", numberInput("fa_int", adsb.intervalSec)),
        field(
          "Group",
          input("fa_group", adsb.group, { placeholder: "everyone" }),
          "Only members of this group see the aircraft. Empty sends to everyone.",
        ),
        field(
          "Source URL",
          input("fa_url", adsb.url),
          "adsb.lol by default. Any service with the same /point/lat/lon/radius API works.",
        ),
        field("API key", input("fa_key", adsb.apiKey, { autocomplete: "off" })),
        subhead("AIS ships (AISHub)"),
        field("Enabled", checkbox("fs_on", ais.enabled, "Show ships from AISHub")),
        field("AISHub user name", input("fs_user", ais.username, { autocomplete: "off" })),
        field("South", input("fs_s", ais.south)),
        field("West", input("fs_w", ais.west)),
        field("North", input("fs_n", ais.north)),
        field("East", input("fs_e", ais.east)),
        field("MMSI list", input("fs_mmsi", ais.mmsi), "Optional, comma separated."),
        field(
          "Update every (seconds)",
          numberInput("fs_int", ais.intervalSec),
          "AISHub allows one request per minute.",
        ),
        field("Group", input("fs_group", ais.group, { placeholder: "everyone" })),
      ],
      directory: [
        "Let people sign in with LDAP or Active Directory accounts. Directory groups become TAK groups.",
        field("Enabled", checkbox("ld_on", ldap.enabled, "Let directory users sign in with their directory password")),
        field("Server URL", input("ld_url", ldap.url, { placeholder: "ldaps://dc.example.org" })),
        field("StartTLS", checkbox("ld_tls", ldap.startTls, "Upgrade ldap:// connections to TLS")),
        field(
          "Skip certificate check",
          checkbox("ld_ins", ldap.insecure, "Do not verify the directory server certificate"),
        ),
        field(
          "Trusted CA file",
          input("ld_ca", ldap.trustFile),
          "Path on this server to the directory's CA certificate (PEM).",
        ),
        field("Service account DN", input("ld_bind", ldap.bindDn, { autocomplete: "off" })),
        field(
          "Service account password",
          input("ld_bpw", ldap.bindPassword, { type: "password", autocomplete: "new-password" }),
        ),
        field("Base DN", input("ld_base", ldap.baseDn, { placeholder: "dc=example,dc=org" })),
        field("User filter", input("ld_filter", ldap.userFilter), "{user} is replaced by the sign-in name."),
        field(
          "User DN template",
          input("ld_udn", ldap.userDn, { placeholder: "uid={user},ou=people,dc=example,dc=org" }),
          "Optional. Signs in directly without a service account.",
        ),
        field(
          "Group filter",
          input("ld_gfilter", ldap.groupFilter, { placeholder: "(&(objectClass=groupOfNames)(member={dn}))" }),
          "Optional. Without it the memberOf attribute is used.",
        ),
        field("Group base DN", input("ld_gbase", ldap.groupBaseDn)),
        field(
          "Group prefix",
          input("ld_gprefix", ldap.groupPrefix, { placeholder: "tak_" }),
          "Only directory groups starting with this become TAK groups, with the prefix removed.",
        ),
        field("Administrator group", input("ld_admin", ldap.adminGroup)),
        field("Callsign attribute", input("ld_cs", ldap.callsignAttribute)),
        field(
          "Directory type",
          select(
            "ld_style",
            [
              ["", "Generic LDAP"],
              ["DS", "Directory server (OpenLDAP, 389)"],
              ["AD", "Active Directory"],
            ],
            ldap.style || "",
          ),
        ),
        field(
          "Nested groups",
          checkbox("ld_nest", ldap.nestedGroups, "Include groups that are members of other groups"),
        ),
        field("Nesting depth", numberInput("ld_depth", ldap.nestedMaxDepth || "")),
        field(
          "Sign in with email",
          checkbox("ld_mail", ldap.loginWithEmail, "Let people sign in with their email address"),
        ),
        field(
          "Read-only group",
          input("ld_ro", ldap.readOnlyGroup || ""),
          "Members of this group can only receive, not send.",
        ),
        field(
          "Read group suffix",
          input("ld_rs", ldap.readGroupSuffix || "", { placeholder: "_READ" }),
          "Directory groups ending with this give receive-only access to the group without the suffix.",
        ),
        field(
          "Write group suffix",
          input("ld_ws", ldap.writeGroupSuffix || "", { placeholder: "_WRITE" }),
          "Directory groups ending with this give send-only access to the group without the suffix.",
        ),
        field("Color attribute", input("ld_color", ldap.colorAttribute || "", { placeholder: "takColor" })),
        field("Role attribute", input("ld_role", ldap.roleAttribute || "", { placeholder: "takRole" })),
        field(
          "Group name pattern",
          input("ld_grx", ldap.groupNameRegex || ""),
          "Optional regular expression that group names must match.",
        ),
        field(
          "User management",
          checkbox("ld_bulk", ldap.bulkImport, "Allow creating and importing directory users from this server"),
        ),
        h(
          "div",
          { class: "full" },
          btn("Test directory sign-in", () => testLdap()),
        ),
      ],
      certs: [
        "Values used for new client certificates and connection packages.",
        field("Organization", input("corg", certs.organization)),
        field("Unit", input("cunit", certs.unit)),
        field("Package password", input("cpw", certs.password), "Password of the .p12 files in connection packages."),
        field("Client validity (days)", numberInput("cdays", certs.clientDays)),
        field("Server validity (days)", numberInput("sdays", certs.serverDays)),
        subhead("External certificate authority"),
        field(
          "Sign device certificates with",
          select(
            "xca_mode",
            [
              ["", "This server's own CA"],
              ["certsrv", "Microsoft AD CS web enrollment (certsrv)"],
              ["command", "A command (certreq, step-ca, Vault...)"],
            ],
            externalCa.mode || "",
          ),
          "The server's own certificate and server links always use this server's CA.",
        ),
        field(
          "certsrv address",
          input("xca_url", externalCa.url || "", { placeholder: "https://ca.corp.example/certsrv" }),
          "Basic authentication must be enabled on the certsrv site.",
        ),
        field("Certificate template", input("xca_tpl", externalCa.template || "", { placeholder: "User" })),
        field("User name", input("xca_user", externalCa.username || "", { placeholder: "CORP\\takserver" })),
        field("Password", input("xca_pw", externalCa.password || "", { type: "password" })),
        field(
          "Skip certificate check",
          checkbox("xca_ins", externalCa.insecure, "Do not verify the certsrv HTTPS certificate"),
        ),
        field(
          "Signing command",
          input("xca_cmd", [externalCa.command || "", ...(externalCa.args || [])].filter(Boolean).join(" "), {
            placeholder: "/usr/local/bin/sign-csr --profile tak",
          }),
          "Gets the request (PEM) on standard input and GOLANGTAKSERVER_CN, and prints the certificate and its chain as PEM.",
        ),
        field(
          "CA chain to trust",
          h(
            "textarea",
            { id: "xca_chain", rows: 4, style: "font-size:12px", placeholder: "-----BEGIN CERTIFICATE-----" },
            externalCa.chainPem || "",
          ),
          "Optional. Fetched from certsrv or taken from the command output when empty.",
        ),
        subhead("Certificate revocation"),
        field(
          "Revocation lists",
          input("rv_crl", (revocation.crlFiles || []).join(", "), { placeholder: "certs/ca.crl" }),
          "CRL files (PEM or DER), comma separated. Relative paths are in the data folder. Listed certificates are refused on every TLS port and on federation.",
        ),
        field(
          "OCSP",
          checkbox("rv_ocsp", revocation.ocsp, "Ask each certificate's OCSP responder whether it is revoked"),
        ),
        field(
          "OCSP responder",
          input("rv_resp", revocation.ocspResponder || "", { placeholder: "from the certificate" }),
          "Optional. Ask this responder instead.",
        ),
        field(
          "Strict",
          checkbox("rv_strict", revocation.strict, "Refuse certificates whose status cannot be determined"),
          "Certificates from this server's own CA are always checked against its own list.",
        ),
        h("div", { class: "full", id: "rev_status" }),
      ],
      updates: [
        "New releases are published on GitHub. Installing one keeps all settings and data.",
        field(
          "Automatic updates",
          checkbox("upd_auto", updates.auto, "Install new releases by themselves"),
          "The server checks every hour and installs at the hour below, then restarts. Devices reconnect by themselves.",
        ),
        field("Install at (hour, 0 to 23, server time)", numberInput("upd_hour", updates.hour)),
        h("div", { class: "full", id: "upd_status" }, "Checking..."),
      ],
      calls: [
        "Voice and video calls between people signed in to the dashboard. A built-in relay (STUN and TURN) connects calls through firewalls and mobile networks.",
        field("Calls", checkbox("cl_on", !calls.disabled, "Allow calls from the dashboard")),
        field(
          "Relay port (UDP)",
          numberInput("cl_port", turnPortForForm(calls.turnPort)),
          "0 turns the relay off; calls then only work when devices can reach each other directly.",
        ),
        field(
          "Relay media ports (UDP)",
          input("cl_range", calls.relayPorts || "49160-49200"),
          "One port per person using the relay. Open this range in cloud firewalls.",
        ),
        field(
          "Relay public address",
          input("cl_addr", calls.relayAddress || "", { placeholder: "same as the public address" }),
          "Only needed when the server is behind NAT and its public IP differs from the public address.",
        ),
      ],
      monitoring: [
        "Expose server metrics to Prometheus, Grafana Agent, Zabbix or any tool that reads the Prometheus format.",
        field(
          "Metrics",
          checkbox("met_on", metrics.enabled, "Serve metrics at /metrics"),
          "On the web ports, for example http://SERVER:8080/metrics.",
        ),
        field(
          "Access token",
          input("met_tok", metrics.token || "", { placeholder: "only administrators can read metrics" }),
          [
            "Scrapers send it as a bearer token. Administrators can also sign in with their user name and password. ",
            btn(
              "Generate a token",
              () => {
                const b = new Uint8Array(24);
                crypto.getRandomValues(b);
                const el = document.getElementById("met_tok");
                el.value = btoa(String.fromCharCode(...b)).replace(/[+/=]/g, "");
                el.dispatchEvent(new Event("input", { bubbles: true }));
                toast("Copy the token now. After saving it is hidden.");
              },
              "small",
            ),
          ],
        ),
        subhead("Amazon CloudWatch"),
        field(
          "CloudWatch",
          checkbox("cw_on", (metrics.cloudwatch || {}).enabled, "Send metrics to Amazon CloudWatch"),
          "Credentials come from the keys below, the AWS environment variables, the shared credentials file, or the instance or task role.",
        ),
        field("Namespace", input("cw_ns", (metrics.cloudwatch || {}).namespace || "", { placeholder: "takserver" })),
        field(
          "Server name dimension",
          input("cw_name", (metrics.cloudwatch || {}).name || ""),
          "Optional. Added to every metric as the Name dimension, to tell servers apart.",
        ),
        field(
          "Region",
          input("cw_region", (metrics.cloudwatch || {}).region || "", {
            placeholder: "from the environment or instance",
          }),
        ),
        field(
          "Every (seconds)",
          numberInput("cw_step", (metrics.cloudwatch || {}).stepSeconds || ""),
          "Empty means 60.",
        ),
        field(
          "Metrics per request",
          numberInput("cw_batch", (metrics.cloudwatch || {}).batchSize || ""),
          "Empty means 20.",
        ),
        field(
          "Endpoint",
          input("cw_ep", (metrics.cloudwatch || {}).endpoint || "", {
            placeholder: "https://monitoring.REGION.amazonaws.com/",
          }),
          "Only for GovCloud endpoints, VPC endpoints or compatible services.",
        ),
        field("Access key ID", input("cw_key", (metrics.cloudwatch || {}).accessKeyId || "", { autocomplete: "off" })),
        field(
          "Secret access key",
          input("cw_secret", (metrics.cloudwatch || {}).secretAccessKey || "", {
            type: "password",
            autocomplete: "new-password",
          }),
        ),
        h("div", { class: "full", id: "cw_status" }),
      ],
      storage: [
        "How long data is kept, and limits that protect the server.",
        subhead("Keep for (days, 0 keeps forever)"),
        field("History", numberInput("rhist", retention.historyDays)),
        checkbox("rsave", retention.saveHistory, "Save new events to the history"),
        field("Offline chat", numberInput("rchat", retention.chatDays)),
        field("Files", numberInput("rfile", retention.fileDays)),
        field("Missions", numberInput("rmis", retention.missionDays)),
        field(
          "Geo chat",
          numberInput("rgeo", retention.geochatDays || ""),
          "Chat messages in the history. Empty keeps them as long as the history.",
        ),
        field(
          "Data packages",
          numberInput("rpkg", retention.packageDays || ""),
          "Mission packages sent to devices. Empty keeps them as long as files.",
        ),
        field(
          "Never delete",
          input("rkeep", (retention.exemptKeywords || []).join(", ")),
          "Files and missions with one of these keywords are kept, comma separated.",
        ),
        field(
          "Cleanup schedule",
          input("rsched", retention.schedule || "", { placeholder: "0 3 * * *" }),
          "Cron schedule (minute hour day month weekday). Empty runs the cleanup every hour.",
        ),
        subhead("Mission archive"),
        field(
          "Archive schedule",
          input("rarch", missionArchive.schedule || "", { placeholder: "off" }),
          "Cron schedule for archiving inactive missions. Empty turns archiving off.",
        ),
        field(
          "Archive after (days without activity)",
          input("rarchd", missionArchive.afterNoActivityDays || "", { type: "number", min: 0, step: "any" }),
        ),
        field(
          "Delete archives after (days)",
          input("rarchx", missionArchive.removeAfterDays || "", { type: "number", min: 0, step: "any" }),
          "Empty keeps archives forever.",
        ),
        field(
          "Activity means",
          h(
            "div",
            null,
            checkbox("rarchc", missionArchive.byNoContentActivity, "Changes to the mission's content"),
            h("br"),
            checkbox("rarchs", missionArchive.byNoSubscriptionActivity, "New subscriptions to the mission"),
          ),
        ),
        subhead("Limits"),
        field("Clients", numberInput("lmax", limits.maxClients)),
        field("Clients per address", numberInput("lip", limits.maxPerIP)),
        field("Largest message (bytes)", numberInput("lmsg", limits.maxMessageBytes)),
        field("Largest upload (MB)", numberInput("lup", limits.maxUploadMB)),
        field("Idle timeout (seconds)", numberInput("lidle", limits.idleTimeoutSec)),
        field("Items replayed", numberInput("lrep", limits.replayLimit)),
        subhead("Rate limits"),
        field(
          "Rate limits",
          checkbox("rl_on", rateLimits.enabled, "Limit how fast each device sends and receives"),
          "Chat, alerts, deletions, direct messages and server links are never limited.",
        ),
        field(
          "Messages a device can send per second",
          input("rl_read", rateLimits.readPerSec, { type: "number", min: 0, step: "any" }),
          "Extra position updates are dropped. 0 means no limit.",
        ),
        field("Send burst", numberInput("rl_rb", rateLimits.readBurst)),
        field(
          "Messages delivered to a device per second",
          input("rl_del", rateLimits.deliveryPerSec, { type: "number", min: 0, step: "any" }),
          "Protects slow links such as radios and satellite. 0 means no limit.",
        ),
        field("Delivery burst", numberInput("rl_db", rateLimits.deliveryBurst)),
        field(
          "New connections per address per minute",
          numberInput("rl_conn", rateLimits.connectPerMinute),
          "Stops reconnect storms and connection floods. 0 means no limit.",
        ),
      ],
    };
    const form = h("form", { novalidate: true });
    const saveForm = saverOf("/api/settings", cfg);
    const sectionEls = new Map();
    for (const s of SETTINGS_SECTIONS) {
      let el;
      if (content[s.id]) {
        const [intro, ...fields] = content[s.id];
        el = h(
          "div",
          { class: "section", "data-sec": s.id },
          h("h2", null, s.title),
          h("p", { class: "intro" }, intro),
          h("div", { class: "grid" }, fields),
        );
        form.append(el);
      } else if (s.id === "maintenance") {
        const row = (title, text, action) =>
          h("div", { class: "row" }, h("div", null, h("b", null, title), h("p", null, text)), action);
        el = h(
          "div",
          { class: "section", "data-sec": s.id },
          h("h2", null, s.title),
          h(
            "div",
            { class: "action-list" },
            row(
              "Restart the server",
              "Applies changes that need a restart. Devices reconnect by themselves.",
              btn(
                "Restart",
                () =>
                  confirmAction(
                    "Restart",
                    "Restart the server now? Devices reconnect automatically.",
                    "Restart",
                    restart,
                  ),
                "",
                "restart",
              ),
            ),
            row(
              "Renew the server certificate",
              "Issues a new certificate for the current address and names.",
              btn("Renew certificate", async () => {
                try {
                  await api("POST", "/api/certs/server/renew");
                  toast("Server certificate renewed");
                } catch (e) {
                  fail(e);
                }
              }),
            ),
            row(
              "Download a backup",
              "Settings, users, certificates, missions and the certificate authority. Keep it somewhere safe.",
              linkBtn("Download backup", "/api/backup", "", "download"),
            ),
            row(
              "Download a full backup",
              "Everything above plus all stored files. Can be large.",
              linkBtn("Download with files", "/api/backup?files=1", "", "download"),
            ),
          ),
          h("h3", { style: "margin-top:24px" }, "Background jobs"),
          h(
            "p",
            { class: "intro" },
            "Work the server does on a schedule. Run one now, or pause it until the next restart.",
          ),
          h("div", { id: "jobs_box" }, "Loading..."),
        );
      } else {
        const saveRaw = saverOf("/api/settings", cfg);
        const raw = h("textarea", { id: "raw", style: "min-height:420px", "aria-label": "All settings as JSON" });
        raw.value = JSON.stringify(cfg, null, 2);
        el = h(
          "div",
          { class: "section", "data-sec": s.id },
          h("h2", null, s.title),
          h(
            "p",
            { class: "intro" },
            "Every option in config.json. Peer passwords are shown as ********; leave them as they are to keep them.",
          ),
          raw,
          h(
            "div",
            { class: "toolbar" },
            btn(
              "Save JSON",
              async () => {
                let obj;
                try {
                  obj = JSON.parse(raw.value);
                } catch (e) {
                  return toast("Not valid JSON: " + e.message, true);
                }
                try {
                  const res = await saveRaw(obj);
                  if (res.restartRequired)
                    confirmAction("Restart required", "Restart now to apply?", "Restart", restart);
                  else toast("Settings saved");
                } catch (e) {
                  fail(e);
                }
              },
              "primary",
            ),
          ),
        );
      }
      sectionEls.set(s.id, el);
    }
    const state = h("span", { class: "state" }, "No unsaved changes");
    const saveBtn = h("button", { type: "submit", class: "primary" }, "Save settings");
    const discard = btn("Discard changes", () => route());
    discard.disabled = true;
    const bar = h("div", { class: "savebar" }, state, discard, saveBtn);
    form.append(bar);
    let dirty = false;
    const setDirty = (d) => {
      dirty = d;
      bar.classList.toggle("dirty", d);
      state.textContent = TR(d ? "Unsaved changes" : "No unsaved changes");
      discard.disabled = !d;
    };
    form.addEventListener("input", () => setDirty(true));
    form.addEventListener("change", () => setDirty(true));
    const beforeUnload = (ev) => {
      if (dirty) {
        ev.preventDefault();
        ev.returnValue = "";
      }
    };
    window.addEventListener("beforeunload", beforeUnload);

    const nav = h("nav", { class: "subnav", "aria-label": "Settings sections" });
    const show = (id) => {
      if (!sectionEls.has(id)) id = "general";
      for (const [k, el] of sectionEls) el.hidden = k !== id;
      bar.hidden = !content[id];
      for (const a of nav.querySelectorAll("a")) {
        a.classList.toggle("active", a.dataset.sec === id);
        if (a.dataset.sec === id) a.setAttribute("aria-current", "true");
        else a.removeAttribute("aria-current");
      }
      history.replaceState(null, "", "#/settings/" + id);
    };
    for (const s of SETTINGS_SECTIONS) {
      nav.append(
        h(
          "a",
          {
            href: "#/settings/" + s.id,
            "data-sec": s.id,
            onclick: (ev) => (ev.preventDefault(), show(s.id), window.scrollTo(0, 0)),
          },
          s.title,
        ),
      );
    }
    main.append(
      h(
        "div",
        { class: "settings" },
        nav,
        h("div", null, form, sectionEls.get("maintenance"), sectionEls.get("advanced")),
      ),
    );
    show(params[0] || "general");

    const ldapFromForm = () =>
      Object.assign({}, ldap, {
        enabled: val(form, "ld_on"),
        url: val(form, "ld_url"),
        startTls: val(form, "ld_tls"),
        insecure: val(form, "ld_ins"),
        trustFile: val(form, "ld_ca"),
        bindDn: val(form, "ld_bind"),
        bindPassword: form.querySelector("#ld_bpw").value,
        baseDn: val(form, "ld_base"),
        userFilter: val(form, "ld_filter"),
        userDn: val(form, "ld_udn"),
        groupFilter: val(form, "ld_gfilter"),
        groupBaseDn: val(form, "ld_gbase"),
        groupPrefix: val(form, "ld_gprefix"),
        adminGroup: val(form, "ld_admin"),
        callsignAttribute: val(form, "ld_cs"),
        style: val(form, "ld_style"),
        nestedGroups: val(form, "ld_nest"),
        nestedMaxDepth: num(form, "ld_depth"),
        loginWithEmail: val(form, "ld_mail"),
        readOnlyGroup: val(form, "ld_ro"),
        readGroupSuffix: val(form, "ld_rs"),
        writeGroupSuffix: val(form, "ld_ws"),
        colorAttribute: val(form, "ld_color"),
        roleAttribute: val(form, "ld_role"),
        groupNameRegex: val(form, "ld_grx"),
        bulkImport: val(form, "ld_bulk"),
      });
    const testLdap = () => {
      const f = h(
        "form",
        { class: "grid" },
        field("User name", input("tu", "", { autocomplete: "off" })),
        field("Password", input("tp", "", { type: "password", autocomplete: "off" })),
      );
      modal("Test directory sign-in", f, [
        { label: "Cancel" },
        {
          label: "Test",
          primary: true,
          run: async () => {
            const r = await api("POST", "/api/ldap/test", {
              username: val(f, "tu"),
              password: f.querySelector("#tp").value,
              config: ldapFromForm(),
            });
            const parts = ["Signed in. Groups: " + (r.groups.join(", ") || TR("none")) + "."];
            if (r.admin) parts.push("Administrator.");
            if (r.callsign) parts.push("Callsign " + r.callsign + ".");
            toast(parts.map(TR).join(" "));
            return true;
          },
        },
      ]);
    };
    form.addEventListener("submit", async (ev) => {
      ev.preventDefault();
      const next = {
        name: val(form, "name"),
        address: val(form, "address"),
        extraNames: splitList(val(form, "extra")),
        bind: val(form, "bind"),
        tileUrl: val(form, "tile"),
        mapSources: val(form, "mapsources"),
        logLevel: val(form, "loglevel"),
        allowAnonymous: val(form, "anon"),
        anonymousGroup: val(form, "anongroup"),
        strictGroups: val(form, "strict"),
        channels: val(form, "channels"),
        protobuf: val(form, "proto"),
        replay: val(form, "replay"),
        ports: Object.assign({}, ports, {
          tcp: num(form, "p_tcp"),
          tcpAlt: num(form, "p_tcpalt"),
          tls: num(form, "p_tls"),
          udp: num(form, "p_udp"),
          http: num(form, "p_http"),
          https: num(form, "p_https"),
          enroll: num(form, "p_enroll"),
          websocket: num(form, "p_ws"),
          api: num(form, "p_api"),
        }),
        mesh: Object.assign({}, mesh, {
          enabled: val(form, "mesh"),
          send: val(form, "meshsend"),
          groups: splitList(val(form, "meshgroups")),
          interface: val(form, "meshif"),
          ttl: num(form, "meshttl"),
        }),
        repeater: { enabled: val(form, "rep"), intervalSec: num(form, "repint") },
        retention: {
          saveHistory: val(form, "rsave"),
          historyDays: num(form, "rhist"),
          chatDays: num(form, "rchat"),
          fileDays: num(form, "rfile"),
          missionDays: num(form, "rmis"),
          geochatDays: num(form, "rgeo"),
          packageDays: num(form, "rpkg"),
          exemptKeywords: splitList(val(form, "rkeep")),
          schedule: val(form, "rsched"),
          missionArchive: {
            schedule: val(form, "rarch"),
            afterNoActivityDays: num(form, "rarchd"),
            removeAfterDays: num(form, "rarchx"),
            byNoContentActivity: val(form, "rarchc"),
            byNoSubscriptionActivity: val(form, "rarchs"),
          },
        },
        missionPolicy: {
          createGroupsRegex: val(form, "mp_regex"),
          deleteRequiresOwner: val(form, "mp_owner"),
          allowGroupChange: val(form, "mp_groups"),
          strictUidMembership: val(form, "mp_uid"),
          disableBroadcastMapItems: val(form, "mp_bcast"),
        },
        oauth: Object.assign({}, oauth, {
          enabled: val(form, "oa_on"),
          loginButton: val(form, "oa_btn"),
          name: val(form, "oa_name"),
          issuer: val(form, "oa_iss"),
          discoveryUrl: val(form, "oa_disc"),
          authEndpoint: val(form, "oa_auth"),
          tokenEndpoint: val(form, "oa_tokep"),
          jwksUrl: val(form, "oa_jwks"),
          clientId: val(form, "oa_cid"),
          clientSecret: form.querySelector("#oa_csec").value,
          redirectUri: val(form, "oa_redir"),
          scope: val(form, "oa_scope"),
          audience: val(form, "oa_aud"),
          usernameClaim: val(form, "oa_ucl"),
          groupsClaim: val(form, "oa_gcl"),
          callsignClaim: val(form, "oa_ccl"),
          groupPrefix: val(form, "oa_gpre"),
          groupNameRegex: val(form, "oa_grx"),
          adminGroup: val(form, "oa_admin"),
          adminClaimName: val(form, "oa_acn"),
          adminClaimValue: val(form, "oa_acv"),
          addAnonymous: val(form, "oa_anon"),
          publicKeys: val(form, "oa_keys").match(/-----BEGIN [A-Z ]+-----[\s\S]+?-----END [A-Z ]+-----/g) || [],
          trustFile: val(form, "oa_trust"),
          insecure: val(form, "oa_ins"),
        }),
        web: Object.assign({}, web, {
          tlsMinVersion: val(form, "wb_tls"),
          tlsCiphers: splitList(val(form, "wb_ciphers")),
          hsts: val(form, "wb_hsts"),
          corsOrigins: splitList(val(form, "wb_cors")),
          corsCredentials: val(form, "wb_corsc"),
          customHeaders: val(form, "wb_headers")
            .split("\n")
            .map((x) => x.trim())
            .filter(Boolean),
          maxHttpHeaderKb: num(form, "wb_hdr"),
          sessionMinutes: num(form, "wb_sess"),
          jsonLogs: val(form, "wb_json"),
          accessLog: val(form, "wb_access"),
          auditLog: val(form, "wb_audit"),
          disableDashboard: val(form, "wb_nodash"),
          contentDir: val(form, "wb_cdir"),
          contentAccess: val(form, "wb_cacc")
            .split("\n")
            .map((l) => l.trim())
            .filter(Boolean)
            .map((l) => {
              const i = l.indexOf(":");
              return i < 0 ? { folder: l } : { folder: l.slice(0, i).trim(), groups: splitList(l.slice(i + 1)) };
            }),
        }),
        qos: Object.assign({}, qos, {
          deliveryEnabled: val(form, "qos_del"),
          deliveryRules: parseRules(val(form, "qos_delr"), "clientThresholdCount", "reportingRateLimitSeconds"),
          readEnabled: val(form, "qos_read"),
          readRules: parseRules(val(form, "qos_readr"), "clientThresholdCount", "reportingRateLimitSeconds"),
          dosEnabled: val(form, "qos_dos"),
          dosIntervalSeconds: num(form, "qos_dosi"),
          dosRules: parseRules(val(form, "qos_dosr"), "clientThresholdCount", "messageLimitPerInterval"),
        }),
        limits: Object.assign({}, limits, {
          maxClients: num(form, "lmax"),
          maxPerIP: num(form, "lip"),
          maxMessageBytes: num(form, "lmsg"),
          maxUploadMB: num(form, "lup"),
          idleTimeoutSec: num(form, "lidle"),
          replayLimit: num(form, "lrep"),
        }),
        metrics: {
          enabled: val(form, "met_on"),
          token: val(form, "met_tok"),
          cloudwatch: {
            enabled: val(form, "cw_on"),
            namespace: val(form, "cw_ns"),
            name: val(form, "cw_name"),
            region: val(form, "cw_region"),
            stepSeconds: num(form, "cw_step"),
            batchSize: num(form, "cw_batch"),
            endpoint: val(form, "cw_ep"),
            accessKeyId: val(form, "cw_key"),
            secretAccessKey: form.querySelector("#cw_secret").value,
          },
        },
        filters: {
          dropTypes: splitList(val(form, "flt_drop")),
          stripDetails: splitList(val(form, "flt_strip")),
          ignoreStaleMessages: val(form, "flt_stale"),
          validateXml: val(form, "flt_valid"),
          validateClientUid: val(form, "flt_uid"),
        },
        calls: {
          disabled: !val(form, "cl_on"),
          turnPort: turnPortFromForm(num(form, "cl_port")),
          relayPorts: val(form, "cl_range") === "49160-49200" ? "" : val(form, "cl_range"),
          relayAddress: val(form, "cl_addr"),
        },
        vbm: {
          vbmEnabled: val(form, "vbm_on"),
          saDisabled: val(form, "vbm_sa"),
          chatDisabled: val(form, "vbm_chat"),
          networkClassification: val(form, "vbm_class"),
          copTool: val(form, "vbm_tool"),
        },
        updates: { auto: val(form, "upd_auto"), hour: Math.min(LAST_HOUR, num(form, "upd_hour")) },
        rateLimits: {
          enabled: val(form, "rl_on"),
          readPerSec: num(form, "rl_read"),
          readBurst: num(form, "rl_rb"),
          deliveryPerSec: num(form, "rl_del"),
          deliveryBurst: num(form, "rl_db"),
          connectPerMinute: num(form, "rl_conn"),
        },
        certificates: Object.assign({}, certs, {
          organization: val(form, "corg"),
          unit: val(form, "cunit"),
          password: val(form, "cpw"),
          clientDays: num(form, "cdays"),
          serverDays: num(form, "sdays"),
          revocation: {
            crlFiles: splitList(val(form, "rv_crl")),
            ocsp: val(form, "rv_ocsp"),
            ocspResponder: val(form, "rv_resp"),
            strict: val(form, "rv_strict"),
          },
          external: (() => {
            const parts = val(form, "xca_cmd").split(/\s+/).filter(Boolean);
            return {
              mode: val(form, "xca_mode"),
              url: val(form, "xca_url"),
              template: val(form, "xca_tpl"),
              username: val(form, "xca_user"),
              password: val(form, "xca_pw"),
              insecure: val(form, "xca_ins"),
              command: parts[0] || "",
              args: parts.slice(1),
              chainPem: form.querySelector("#xca_chain").value.trim(),
            };
          })(),
        }),
        ldap: ldapFromForm(),
        meshtastic: Object.assign({}, meshtastic, {
          enabled: val(form, "mt_on"),
          brokerPort: num(form, "mt_port"),
          brokerAnonymous: val(form, "mt_anon"),
          upstream: val(form, "mt_up"),
          root: val(form, "mt_root"),
          channels: splitList(val(form, "mt_ch")).map((p) => {
            const i = p.indexOf("=");
            return i < 0 ? { name: p, key: "AQ==" } : { name: p.slice(0, i).trim(), key: p.slice(i + 1).trim() };
          }),
          downlink: val(form, "mt_down"),
          downlinkChannel: val(form, "mt_dch"),
          intervalSec: num(form, "mt_int"),
          group: val(form, "mt_group"),
        }),
        telegram: Object.assign({}, telegram, {
          enabled: val(form, "tg_on"),
          token: val(form, "tg_token"),
          chatId: val(form, "tg_chat"),
          chat: val(form, "tg_msg"),
          alerts: val(form, "tg_alert"),
          locations: val(form, "tg_loc"),
          group: val(form, "tg_group"),
        }),
        letsEncrypt: Object.assign({}, letsEncrypt, {
          enabled: val(form, "le_on"),
          domains: splitList(val(form, "le_dom")),
          email: val(form, "le_mail"),
          challengePort: num(form, "le_port"),
        }),
        email: Object.assign({}, email, {
          enabled: val(form, "em_on"),
          host: val(form, "em_host"),
          port: num(form, "em_port"),
          security: val(form, "em_sec"),
          username: val(form, "em_user"),
          password: val(form, "em_pw"),
          from: val(form, "em_from"),
          publicUrl: val(form, "em_url"),
          allowRegistration: val(form, "em_reg"),
          approveRegistrations: val(form, "em_appr"),
          allowedDomains: splitList(val(form, "em_allow")),
          blockedDomains: splitList(val(form, "em_block")),
          registrationGroups: splitList(val(form, "em_groups")),
          whitelist: parseWhitelist(val(form, "em_wl")),
        }),
        locate: Object.assign({}, locate, {
          enabled: val(form, "lo_on"),
          public: val(form, "lo_pub"),
          group: val(form, "lo_group"),
          mission: val(form, "lo_mis"),
          cotType: val(form, "lo_type"),
        }),
        voice: Object.assign({}, voice, {
          enabled: val(form, "vo_on"),
          port: num(form, "vo_port"),
          anonymous: val(form, "vo_anon"),
          maxUsers: num(form, "vo_max"),
          welcome: val(form, "vo_welcome"),
        }),
        videoServer: Object.assign({}, videoServer, {
          enabled: val(form, "vs_on"),
          rtspPort: num(form, "vs_rtsp"),
          rtspsPort: num(form, "vs_rtsps"),
          rtmpPort: num(form, "vs_rtmp"),
          rtpPort: num(form, "vs_rtp"),
          publicViewing: val(form, "vs_ar"),
          anonymousPublish: val(form, "vs_ap"),
          maxStreams: num(form, "vs_max"),
          record: val(form, "vs_rec"),
          recordPaths: splitList(val(form, "vs_recp")),
          recordMinutes: num(form, "vs_recm"),
          recordDays: num(form, "vs_recd"),
          hideUAS: !val(form, "vs_uas"),
        }),
        feeds: {
          adsb: Object.assign({}, adsb, {
            enabled: val(form, "fa_on"),
            lat: num(form, "fa_lat"),
            lon: num(form, "fa_lon"),
            radiusNm: num(form, "fa_rad"),
            intervalSec: num(form, "fa_int"),
            group: val(form, "fa_group"),
            url: val(form, "fa_url"),
            apiKey: val(form, "fa_key"),
          }),
          ais: Object.assign({}, ais, {
            enabled: val(form, "fs_on"),
            username: val(form, "fs_user"),
            south: num(form, "fs_s"),
            west: num(form, "fs_w"),
            north: num(form, "fs_n"),
            east: num(form, "fs_e"),
            mmsi: val(form, "fs_mmsi"),
            intervalSec: num(form, "fs_int"),
            group: val(form, "fs_group"),
          }),
        },
      };
      try {
        const res = await saveForm(next);
        setDirty(false);
        if (res.restartRequired) {
          confirmAction(
            "Restart required",
            "The new settings take effect after a restart. Restart now?",
            "Restart",
            restart,
          );
        } else {
          toast("Settings saved");
        }
      } catch (e) {
        fail(e);
      }
    });
    return () => window.removeEventListener("beforeunload", beforeUnload);
  }

  async function restart() {
    await api("POST", "/api/restart");
    toast("Restarting...");
    disconnectStream();
    const started = Date.now();
    await new Promise((r) => setTimeout(r, RESTART_POLL_MS));
    for (;;) {
      try {
        await api("GET", "/api/me");
        break;
      } catch (e) {
        if (Date.now() - started > RESTART_WAIT_MS) {
          toast("The server has not come back yet. Reload the page in a moment.", true);
          return;
        }
        await new Promise((r) => setTimeout(r, 1000));
      }
    }
    toast("Server restarted");
    connectStream();
    route();
  }

  async function pageLogs(main) {
    pageHead(main, "Logs", "The server log, live. Warnings are bold and errors are highlighted.");
    const view = h("div", { class: "log-view", role: "log" });
    const filter = h("input", {
      type: "search",
      id: "lfilter",
      placeholder: "Filter the log",
      "aria-label": "Filter the log",
    });
    let paused = false;
    const pauseBtn = btn("Pause", () => {
      paused = !paused;
      pauseBtn.textContent = TR(paused ? "Resume" : "Pause");
    });
    main.append(
      h(
        "div",
        { class: "toolbar" },
        filter,
        pauseBtn,
        btn("Clear", () => clear(view)),
        h("span", { class: "grow" }),
      ),
      view,
    );
    const add = (line) => {
      let cls = "";
      if (/ ERROR /.test(line)) cls = "error";
      else if (/ WARN /.test(line)) cls = "warn";
      const el = h("div", { class: cls }, line);
      const f = filter.value.trim().toLowerCase();
      if (f && !line.toLowerCase().includes(f)) el.style.display = "none";
      const atBottom = view.scrollTop + view.clientHeight >= view.scrollHeight - SCROLL_SLACK_PX;
      view.append(el);
      while (view.childNodes.length > MAX_LOG_LINES) view.firstChild.remove();
      if (atBottom && !paused) view.scrollTop = view.scrollHeight;
    };
    filter.addEventListener("input", () => {
      const f = filter.value.trim().toLowerCase();
      for (const el of view.childNodes) el.style.display = !f || el.textContent.toLowerCase().includes(f) ? "" : "none";
    });
    const lines = await api("GET", "/api/logs?n=1000");
    (lines || []).forEach(add);
    view.scrollTop = view.scrollHeight;
    const proto = location.protocol === "https:" ? "wss://" : "ws://"; // nosemgrep -- follows the scheme the page was loaded with
    let ws = null,
      closed = false,
      buffer = [];
    const open = () => {
      ws = new WebSocket(proto + location.host + "/api/logs/stream");
      ws.onmessage = (ev) => {
        if (paused) {
          buffer.push(ev.data);
          if (buffer.length > MAX_LOG_LINES) buffer.shift();
        } else {
          buffer.forEach(add);
          buffer = [];
          add(ev.data);
        }
      };
      ws.onclose = () => {
        if (!closed) setTimeout(open, LOG_RECONNECT_MS);
      };
    };
    open();
    return () => {
      closed = true;
      if (ws) ws.close();
    };
  }

  async function pageTokens(main) {
    pageHead(
      main,
      "API tokens",
      'Tokens let scripts and other software use the API without a password. Send them as "Authorization: Bearer TOKEN".',
      btn("New token", () => create(), "primary", "plus"),
    );
    const box = h("div");
    main.append(box);
    const load = async () => {
      const list = await api("GET", "/api/tokens");
      clear(box).append(
        table(
          [
            { title: "Name", key: "name" },
            { title: "User", key: "user" },
            { title: "Kind", key: "kind" },
            { title: "Created", cls: "nowrap", render: (r) => fmtDate(r.created) },
            {
              title: "Expires",
              cls: "nowrap",
              render: (r) =>
                r.expires && new Date(r.expires).getFullYear() >= FIRST_REAL_YEAR ? fmtTime(r.expires) : "never",
            },
            { title: "Uses", render: (r) => (r.uses || 0) + (r.maxUses ? " of " + r.maxUses : "") },
            { title: "Last used", render: (r) => fmtAgo(r.lastUsed) },
            {
              title: "",
              cls: "actions",
              render: (r) =>
                btn("Delete", () =>
                  confirmAction(
                    "Delete token",
                    "Delete this token? Software using it stops working.",
                    "Delete",
                    async () => {
                      await api("DELETE", "/api/tokens/" + enc(r.id));
                      load().catch(fail);
                    },
                  ),
                ),
            },
          ],
          list,
          "No tokens yet.",
        ),
      );
    };
    const create = () => {
      const f = h(
        "form",
        { class: "grid" },
        field("Name", input("tname", "", { required: true })),
        field("Valid for (days)", input("tdays", "365", { type: "number", min: 0 }), "0 means it never expires."),
        S.me.admin ? field("For user", input("tuser", S.me.user)) : null,
      );
      modal("New API token", f, [
        { label: "Cancel" },
        {
          label: "Create",
          primary: true,
          run: async () => {
            const r = await api("POST", "/api/tokens", {
              name: val(f, "tname"),
              days: num(f, "tdays"),
              user: S.me.admin ? val(f, "tuser") : undefined,
            });
            load().catch(fail);
            modal(
              "Token created",
              h(
                "div",
                null,
                h("p", null, "Copy the token now. It is not shown again."),
                h("p", { class: "mono break" }, h("b", null, r.token)),
              ),
              [
                { label: "Copy", run: () => (copy(r.token), true) },
                { label: "Done", primary: true },
              ],
            );
          },
        },
      ]);
    };
    await load();
  }

  async function pageAccount(main) {
    pageHead(main, "My account", null, btn("Sign out", signOut, "", "signout"));
    if (S.me.initialPassword)
      main.append(
        h("div", { class: "notice inv" }, "You are signed in with the generated password. Choose your own below."),
      );
    main.append(
      h("h2", null, "Account"),
      kv([
        ["User", S.me.user],
        ["Role", S.me.admin ? "administrator" : "user"],
        ["Groups", joined(S.me.groups)],
        ["Server", S.me.server + " " + (S.me.version || "")],
      ]),
    );
    const f = h(
      "form",
      { class: "grid" },
      h("h2", { class: "full" }, "Change password"),
      field(
        "Current password",
        input("cur", "", { type: "password", autocomplete: "current-password", required: true }),
      ),
      field(
        "New password",
        input("npw", "", { type: "password", autocomplete: "new-password", required: true, minlength: 8 }),
      ),
      field(
        "Repeat new password",
        input("npw2", "", { type: "password", autocomplete: "new-password", required: true, minlength: 8 }),
      ),
      h("div", { class: "full" }, h("button", { type: "submit", class: "primary" }, "Change password")),
    );
    f.addEventListener("submit", async (ev) => {
      ev.preventDefault();
      if (val(f, "npw") !== val(f, "npw2")) return toast("The new passwords do not match", true);
      try {
        await api("PUT", "/api/me/password", {
          current: f.querySelector("#cur").value,
          password: f.querySelector("#npw").value,
        });
        S.me.initialPassword = false;
        f.reset();
        toast("Password changed");
      } catch (e) {
        fail(e);
      }
    });
    const sec = h("div");
    main.append(f, h("h2", null, "Email and two-step sign-in"), sec);
    const loadSec = async () => {
      const account = await api("GET", "/api/account");
      const emailForm = h(
        "form",
        { class: "grid" },
        field(
          "Email",
          input("aemail", account.email || "", { type: "email", autocomplete: "email" }),
          "Used for password resets" +
            (account.emailEnabled ? " and sign-in codes." : ". Email is not set up on this server yet."),
        ),
        field(
          "Password",
          input("apw", "", { type: "password", autocomplete: "current-password", required: true }),
          "Confirm with your password.",
        ),
        h("div", { class: "full" }, h("button", { type: "submit" }, "Save email")),
      );
      emailForm.addEventListener("submit", async (ev) => {
        ev.preventDefault();
        try {
          await api("PUT", "/api/account/email", {
            email: val(emailForm, "aemail"),
            password: emailForm.querySelector("#apw").value,
          });
          toast("Email saved");
          loadSec().catch(fail);
        } catch (e) {
          fail(e);
        }
      });
      const showCodes = (codes) =>
        modal(
          "Save your recovery codes",
          h(
            "div",
            null,
            h(
              "p",
              null,
              "Each code signs you in once if you lose your phone or email. Keep them somewhere safe; they are not shown again.",
            ),
            h("pre", { class: "mono codes" }, codes.join("\n")),
            copyButton(codes.join("\n"), "Copy codes"),
          ),
          [{ label: "I saved them", primary: true }],
        );
      const twoStep = h("div", { class: "grid" });
      if (account.twoFactor) {
        twoStep.append(
          h(
            "p",
            { class: "full" },
            "Two-step sign-in is on with " +
              TR(account.twoFactor === "totp" ? "an authenticator app" : "email codes") +
              ". " +
              account.recoveryCodes +
              " recovery codes left.",
          ),
          h(
            "div",
            { class: "full" },
            btn("Turn off", () => {
              const pf = h(
                "form",
                { class: "grid" },
                field(
                  "Password",
                  input("offpw", "", { type: "password", autocomplete: "current-password", required: true }),
                ),
              );
              modal("Turn off two-step sign-in", pf, [
                { label: "Cancel" },
                {
                  label: "Turn off",
                  primary: true,
                  run: async () => {
                    await api("DELETE", "/api/account/2fa", { password: pf.querySelector("#offpw").value });
                    toast("Two-step sign-in is off");
                    loadSec().catch(fail);
                  },
                },
              ]);
            }),
          ),
        );
      } else {
        twoStep.append(
          h(
            "p",
            { class: "full" },
            "Ask for a code from your phone or email after your password when you sign in to this dashboard. TAK apps keep using the password or certificate alone.",
          ),
          h(
            "div",
            { class: "full toolbar" },
            btn(
              "Use an authenticator app",
              async () => {
                try {
                  const st = await api("POST", "/api/account/2fa/totp");
                  const qr = h(
                    "div",
                    { class: "qr" },
                    h("img", {
                      src: "data:image/svg+xml;charset=utf-8," + encodeURIComponent(st.qr),
                      alt: "QR code",
                      width: 240,
                      height: 240,
                    }),
                  );
                  const cf = h(
                    "form",
                    { class: "grid" },
                    h("div", { class: "full" }, qr),
                    h(
                      "p",
                      { class: "full small" },
                      "Scan this in Google Authenticator, Microsoft Authenticator or a similar app, or enter the key ",
                      h("span", { class: "mono" }, st.secret.replace(/(.{4})/g, "$1 ").trim()),
                      ".",
                    ),
                    field(
                      "Code from the app",
                      input("tcode", "", { inputmode: "numeric", autocomplete: "one-time-code", required: true }),
                    ),
                  );
                  modal("Set up an authenticator app", cf, [
                    { label: "Cancel" },
                    {
                      label: "Turn on",
                      primary: true,
                      run: async () => {
                        const r = await api("POST", "/api/account/2fa/enable", {
                          method: "totp",
                          code: cf.querySelector("#tcode").value,
                        });
                        loadSec().catch(fail);
                        setTimeout(() => showCodes(r.recoveryCodes), SHOW_CODES_DELAY_MS);
                      },
                    },
                  ]);
                } catch (e) {
                  fail(e);
                }
              },
              "primary",
            ),
            account.emailEnabled && account.email
              ? btn("Use email codes", async () => {
                  try {
                    await api("POST", "/api/account/2fa/enable", { method: "email" });
                    const cf = h(
                      "form",
                      { class: "grid" },
                      h("p", { class: "full" }, "We sent a code to " + account.email + "."),
                      field(
                        "Code",
                        input("ecode", "", { inputmode: "numeric", autocomplete: "one-time-code", required: true }),
                      ),
                    );
                    modal("Confirm email codes", cf, [
                      { label: "Cancel" },
                      {
                        label: "Turn on",
                        primary: true,
                        run: async () => {
                          const r = await api("POST", "/api/account/2fa/enable", {
                            method: "email",
                            code: cf.querySelector("#ecode").value,
                          });
                          loadSec().catch(fail);
                          setTimeout(() => showCodes(r.recoveryCodes), SHOW_CODES_DELAY_MS);
                        },
                      },
                    ]);
                  } catch (e) {
                    fail(e);
                  }
                })
              : null,
          ),
        );
      }
      clear(sec).append(emailForm, twoStep);
    };
    loadSec().catch(fail);
    const t = theme();
    const themeSel = select(
      "theme",
      [
        ["auto", "Follow the system"],
        ["light", "Light"],
        ["dark", "Dark"],
      ],
      t,
    );
    themeSel.addEventListener("change", () => setTheme(themeSel.value));
    main.append(
      h("h2", null, "Display"),
      h("form", { class: "grid" }, field("Theme", themeSel), field("Language", langSelect("lang"))),
    );
  }

  window.addEventListener("hashchange", route);
  boot();
})();
