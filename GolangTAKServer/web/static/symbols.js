(function () {
  "use strict";

  const FILL = { friend: "#80e0ff", hostile: "#ff8080", neutral: "#aaffaa", unknown: "#ffff80" };

  // Frame sizes as multiples of the symbol size, with top and bottom measured down from the symbol's center.
  const FRAMES = {
    friend: {
      ground: { halfWidth: 1.5, top: -1, bottom: 1 },
      air: { halfWidth: 1, top: -1.2, bottom: 0.4 },
      sub: { halfWidth: 1, top: -0.4, bottom: 1.2 },
      other: { halfWidth: 1, top: -1, bottom: 1 },
    },
    hostile: {
      air: { halfWidth: 1.1, top: -1.4, bottom: 0.6 },
      sub: { halfWidth: 1.1, top: -0.6, bottom: 1.4 },
      other: { halfWidth: 1.35, top: -1.35, bottom: 1.35 },
    },
    neutral: {
      air: { halfWidth: 1, top: -1.2, bottom: 0.6 },
      sub: { halfWidth: 1, top: -0.6, bottom: 1.2 },
      other: { halfWidth: 1, top: -1, bottom: 1 },
    },
    unknown: {
      air: { halfWidth: 1.8, top: -1.2, bottom: 0.6 },
      sub: { halfWidth: 1.8, top: -0.6, bottom: 1.2 },
      other: { halfWidth: 1.2, top: -1.2, bottom: 1.2 },
    },
  };

  // Other frame details as multiples of the symbol size or of the frame's half width.
  const FRAME_DETAIL = {
    hostilePointStart: 0.9,
    unknownCloverAirOrSub: 1.6,
    unknownCloverGround: 1.1,
    friendInstallationHalfWidth: 0.35,
    installationBarHalfWidth: 0.3,
    installationBarHeight: 0.35,
    installationBarGap: 0.4,
    spaceBandHeight: 0.45,
    clipReach: 3,
  };

  // Line width and dash lengths in pixels, growing with the symbol size.
  const STROKE = {
    minWidthPx: 1.2,
    widthPerSize: 1 / 7,
    minDashPx: 3,
    dashPerSize: 1 / 3,
    minGapPx: 2,
    gapPerSize: 1 / 4,
  };

  // The box an icon is drawn in, as multiples of the symbol size.
  const ICON_BOX = {
    hostile: { halfWidth: 0.62, halfHeight: 0.62 },
    friendUnit: { halfWidth: 0.95, halfHeight: 0.62 },
    other: { halfWidth: 0.7, halfHeight: 0.7 },
  };

  // Icons as drawing steps on a grid from -10 to 10 across the icon box, with each kind of step drawn by drawStep.
  const GLYPHS = [
    {
      dim: "G",
      codes: ["U-C-I"],
      when: (fn) => fn.includes("I-Z") || fn.includes("I-A"),
      steps: [
        ["line", [-10, -10], [10, 10]],
        ["line", [-10, 10], [10, -10]],
        ["ring", 0, 0, 6, 4.5],
      ],
    },
    {
      dim: "G",
      codes: ["U-C-I"],
      steps: [
        ["line", [-10, -10], [10, 10]],
        ["line", [-10, 10], [10, -10]],
      ],
    },
    { dim: "G", codes: ["U-C-A"], steps: [["ring", 0, 0, 6.5, 5]] },
    { dim: "G", codes: ["U-C-R"], steps: [["line", [-10, 10], [10, -10]]] },
    { dim: "G", codes: ["U-C-F"], steps: [["dot", 0, 0, 3, 1.8]] },
    {
      dim: "G",
      codes: ["U-C-E"],
      steps: [
        ["line", [-6, 3.5], [-6, -3.5], [6, -3.5], [6, 3.5]],
        ["line", [0, -3.5], [0, 3.5]],
      ],
    },
    { dim: "G", codes: ["U-C-D"], steps: [["arc", 0, 10, 7, 207, 333]] },
    { dim: "G", codes: ["U-C-V"], steps: [["shape", [-7, -4], [7, 4], [7, -4], [-7, 4]]] },
    { dim: "G", codes: ["U-C-S"], steps: [["line", [-5, 5], [0, -5], [5, 5]]] },
    { dim: "G", codes: ["U-S-M", "U-C-M"], prefixes: ["I-M"], steps: [["plus", 7]] },
    { dim: "G", codes: ["U-S"], steps: [["line", [-10, 5.5], [10, 5.5]]] },
    { dim: "G", exact: ["U-C"], steps: [["text", "CBT"]] },
    { dim: "G", codes: ["U-C", "U-U"], steps: [["line", [-4, 0], [4, 0]]] },
    {
      dim: "G",
      codes: ["E-V"],
      steps: [
        ["line", [-6, -1.5], [6, -1.5]],
        ["dot", -3.5, 2.5, 1.8, 1.4],
        ["dot", 3.5, 2.5, 1.8, 1.4],
      ],
    },
    {
      dim: "G",
      codes: ["E-W"],
      steps: [
        ["line", [0, 7], [0, -7]],
        ["line", [-3, -3.5], [0, -7], [3, -3.5]],
      ],
    },
    { dim: "A", codes: ["M-F-Q", "C-F-Q"], exact: ["M-Q", "Q"], steps: [["line", [-8, -3], [0, 3], [8, -3]]] },
    {
      dim: "A",
      codes: ["M-H", "C-H"],
      exact: ["H"],
      steps: [["shape", [-6.5, -3.5], [6.5, 3.5], [6.5, -3.5], [-6.5, 3.5]]],
    },
    {
      dim: "A",
      codes: ["M-F", "C-F"],
      exact: ["F", "M", "C"],
      steps: [
        ["line", [0, -4.5], [0, 7]],
        ["line", [-6.5, 1], [0, -1], [6.5, 1]],
        ["line", [-2.5, 7], [2.5, 7]],
      ],
    },
    {
      dim: "S",
      any: true,
      steps: [
        ["outline", [-8, -1], [8, -1], [4.5, 5], [-4.5, 5]],
        ["line", [0, -1], [0, -6]],
      ],
    },
    { dim: "U", any: true, steps: [["disc", 0, 0, 7.5, 2.8]] },
  ];

  const FULL_TURN = Math.PI * 2;
  const GRID_HALF = 10;
  // Text inside a symbol, such as CBT for a combat unit, is this many grid steps tall and never smaller than the minimum.
  const TEXT_GRID_HEIGHT = 9;
  const TEXT_MIN_PX = 5;

  function parse(type) {
    const p = (type || "").split("-");
    if (p[0] !== "a" || p.length < 2) return null;
    const a = p[1];
    let aff = "unknown";
    if (a === "f" || a === "a") aff = "friend";
    else if (a === "h" || a === "s" || a === "j" || a === "k") aff = "hostile";
    else if (a === "n") aff = "neutral";
    const dim = p[2] || "Z";
    const fn = p.slice(3).join("-");
    return {
      aff: aff,
      dashed: a === "a" || a === "s" || a === "p",
      dim: dim,
      fn: fn,
      ground: groundKind(dim, fn),
    };
  }

  function groundKind(dim, fn) {
    if (dim !== "G") return "";
    if (fn.startsWith("E")) return "equipment";
    if (fn.startsWith("I")) return "installation";
    return "unit";
  }

  function isAir(sym) {
    return sym.dim === "A" || sym.dim === "P";
  }

  function frameBox(s, sym) {
    const frames = FRAMES[sym.aff];
    let place = "other";
    if (isAir(sym)) place = "air";
    else if (sym.dim === "U") place = "sub";
    else if (sym.dim === "G" && sym.ground !== "equipment" && frames.ground) place = "ground";
    const f = frames[place];
    return { w: s * f.halfWidth, top: s * f.top, bottom: s * f.bottom };
  }

  // Four half circles around a square, reaching size from the center in each direction.
  function clover(p, cx, cy, size) {
    const r = size / 2;
    p.moveTo(cx - r, cy - r);
    p.arc(cx, cy - r, r, Math.PI, 0);
    p.arc(cx + r, cy, r, -Math.PI / 2, Math.PI / 2);
    p.arc(cx, cy + r, r, 0, Math.PI);
    p.arc(cx - r, cy, r, Math.PI / 2, -Math.PI / 2);
    p.closePath();
  }

  function framePaths(x, y, s, sym) {
    const b = frameBox(s, sym);
    const fill = new Path2D();
    const line = new Path2D();
    const air = isAir(sym);
    const sub = sym.dim === "U";
    const w = b.w;
    const top = y + b.top;
    const bottom = y + b.bottom;
    const both = (draw) => {
      draw(fill);
      draw(line);
    };
    if (sym.aff === "friend") {
      if (air || sub) {
        // Half ellipse that fills the frame box, opening down for air and up for subsurface.
        if (sub) line.ellipse(x, top, w, bottom - top, 0, 0, Math.PI);
        else line.ellipse(x, bottom, w, bottom - top, 0, Math.PI, FULL_TURN);
        fill.addPath(line);
        fill.closePath();
      } else if (sym.dim === "G" && sym.ground !== "equipment") {
        both((p) => p.rect(x - w, top, w * 2, bottom - top));
        if (sym.ground === "installation") {
          const barHalfWidth = w * FRAME_DETAIL.friendInstallationHalfWidth;
          const barHeight = s * FRAME_DETAIL.installationBarHeight;
          both((p) => p.rect(x - barHalfWidth, top - barHeight, barHalfWidth * 2, barHeight));
        }
      } else {
        both((p) => p.arc(x, y, w, 0, FULL_TURN));
      }
    } else if (sym.aff === "hostile") {
      if (air || sub) {
        const base = sub ? top : bottom;
        const tip = sub ? bottom : top;
        const shoulder = w * FRAME_DETAIL.hostilePointStart;
        const pointStart = sub ? bottom - shoulder : top + shoulder;
        line.moveTo(x - w, base);
        line.lineTo(x - w, pointStart);
        line.lineTo(x, tip);
        line.lineTo(x + w, pointStart);
        line.lineTo(x + w, base);
        fill.addPath(line);
        fill.closePath();
      } else {
        both((p) => {
          p.moveTo(x, top);
          p.lineTo(x + w, y);
          p.lineTo(x, bottom);
          p.lineTo(x - w, y);
          p.closePath();
        });
      }
    } else if (sym.aff === "neutral") {
      if (air || sub) {
        const base = sub ? top : bottom;
        const far = sub ? bottom : top;
        line.moveTo(x - w, base);
        line.lineTo(x - w, far);
        line.lineTo(x + w, far);
        line.lineTo(x + w, base);
        fill.addPath(line);
        fill.closePath();
      } else {
        both((p) => p.rect(x - w, top, w * 2, bottom - top));
      }
    } else if (air || sub) {
      const base = sub ? top : bottom;
      both((p) => clover(p, x, base, s * FRAME_DETAIL.unknownCloverAirOrSub));
      const reach = s * FRAME_DETAIL.clipReach;
      const clip = new Path2D();
      if (sub) clip.rect(x - reach, base, reach * 2, reach);
      else clip.rect(x - reach, base - reach, reach * 2, reach);
      return { fill: fill, line: line, box: b, clip: clip };
    } else {
      both((p) => clover(p, x, y, s * FRAME_DETAIL.unknownCloverGround));
    }
    return { fill: fill, line: line, box: b };
  }

  function lineWidth(s) {
    return Math.max(STROKE.minWidthPx, s * STROKE.widthPerSize);
  }

  function glyphFor(sym) {
    const fn = sym.fn;
    const has = (code) => fn === code || fn.startsWith(code + "-");
    return GLYPHS.find((g) => {
      if (g.dim !== sym.dim) return false;
      if (g.any) return fn !== "";
      const byCode = (g.codes || []).some(has);
      const byName = (g.exact || []).includes(fn);
      const byPrefix = (g.prefixes || []).some((p) => fn.startsWith(p));
      return (byCode || byName || byPrefix) && (!g.when || g.when(fn));
    });
  }

  function iconBox(s, sym) {
    let box = ICON_BOX.other;
    if (sym.aff === "hostile") box = ICON_BOX.hostile;
    else if (sym.aff === "friend" && sym.ground === "unit") box = ICON_BOX.friendUnit;
    return { halfWidth: s * box.halfWidth, halfHeight: s * box.halfHeight };
  }

  // Draws one glyph step, where at turns grid points into pixels and scale holds pixels per grid step.
  function drawStep(ctx, step, at, scale) {
    const [kind, ...v] = step;
    ctx.beginPath();
    if (kind === "line" || kind === "outline" || kind === "shape") {
      v.forEach(([gx, gy], i) => {
        const [px, py] = at(gx, gy);
        if (i === 0) ctx.moveTo(px, py);
        else ctx.lineTo(px, py);
      });
      if (kind !== "line") ctx.closePath();
      if (kind === "shape") ctx.fill();
      else ctx.stroke();
    } else if (kind === "ring" || kind === "disc") {
      const [cx, cy, rx, ry] = v;
      const [px, py] = at(cx, cy);
      ctx.ellipse(px, py, rx * scale.x, ry * scale.y, 0, 0, FULL_TURN);
      if (kind === "disc") ctx.fill();
      else ctx.stroke();
    } else if (kind === "dot") {
      const [cx, cy, r, minPixels] = v;
      const [px, py] = at(cx, cy);
      ctx.arc(px, py, Math.max(minPixels, r * scale.y), 0, FULL_TURN);
      ctx.fill();
    } else if (kind === "arc") {
      const [cx, cy, r, startDegrees, endDegrees] = v;
      const [px, py] = at(cx, cy);
      const toRadians = Math.PI / 180;
      ctx.arc(px, py, r * scale.x, startDegrees * toRadians, endDegrees * toRadians);
      ctx.stroke();
    } else if (kind === "text") {
      const [px, py] = at(0, 0);
      ctx.font =
        "700 " +
        Math.max(TEXT_MIN_PX, scale.y * TEXT_GRID_HEIGHT) +
        "px 'Atkinson Hyperlegible Next', system-ui, sans-serif";
      ctx.textAlign = "center";
      ctx.textBaseline = "middle";
      ctx.fillText(v[0], px, py);
    } else if (kind === "plus") {
      const arm = v[0] * scale.y;
      const [px, py] = at(0, 0);
      ctx.moveTo(px, py - arm);
      ctx.lineTo(px, py + arm);
      ctx.moveTo(px - arm, py);
      ctx.lineTo(px + arm, py);
      ctx.stroke();
    }
  }

  function icon(ctx, x, y0, s, sym, ink, box) {
    const glyph = glyphFor(sym);
    if (!glyph) return false;
    const middle = sym.dim === "A" || sym.dim === "P" || sym.dim === "U";
    const y = middle ? y0 + (box.top + box.bottom) / 2 : y0;
    const size = iconBox(s, sym);
    const scale = { x: size.halfWidth / GRID_HALF, y: size.halfHeight / GRID_HALF };
    const at = (gx, gy) => [x + gx * scale.x, y + gy * scale.y];
    ctx.save();
    ctx.strokeStyle = ink;
    ctx.fillStyle = ink;
    ctx.lineWidth = lineWidth(s);
    ctx.lineCap = "round";
    ctx.lineJoin = "round";
    glyph.steps.forEach((step) => drawStep(ctx, step, at, scale));
    ctx.restore();
    return true;
  }

  const MilSym = {
    fill: FILL,
    parse: parse,
    // Returns the symbol size at which a type's frame fits a square this many pixels across, as ATAK sizes them.
    fitSize(type, boxPx) {
      const sym = parse(type);
      if (!sym) return null;
      const unit = frameBox(1, sym);
      return boxPx / Math.max(unit.w * 2, unit.bottom - unit.top);
    },
    draw(ctx, type, x, y, s, ink, opts) {
      const sym = parse(type);
      if (!sym) return null;
      const fp = framePaths(x, y, s, sym);
      ctx.save();
      if (fp.clip) ctx.clip(fp.clip);
      ctx.fillStyle = (opts && opts.fill) || FILL[sym.aff];
      ctx.fill(fp.fill);
      ctx.strokeStyle = ink;
      ctx.lineWidth = lineWidth(s);
      ctx.lineJoin = "round";
      if (sym.dashed) {
        const dash = Math.max(STROKE.minDashPx, s * STROKE.dashPerSize);
        const gap = Math.max(STROKE.minGapPx, s * STROKE.gapPerSize);
        ctx.setLineDash([dash, gap]);
      }
      ctx.stroke(fp.line);
      ctx.restore();
      if (sym.dim === "P") {
        // A dark band across the top of the frame marks a space track.
        const reach = s * FRAME_DETAIL.clipReach;
        ctx.save();
        if (fp.clip) ctx.clip(fp.clip);
        ctx.clip(fp.fill);
        ctx.fillStyle = ink;
        ctx.fillRect(x - reach, y + fp.box.top - s, reach * 2, s * (1 + FRAME_DETAIL.spaceBandHeight));
        ctx.restore();
      }
      if (sym.ground === "installation" && sym.aff !== "friend") {
        const halfWidth = fp.box.w * FRAME_DETAIL.installationBarHalfWidth;
        const gap = s * FRAME_DETAIL.installationBarGap;
        ctx.save();
        ctx.fillStyle = ink;
        ctx.fillRect(x - halfWidth, y + fp.box.top - gap, halfWidth * 2, s * FRAME_DETAIL.installationBarHeight);
        ctx.restore();
      }
      icon(ctx, x, y, s, sym, ink, fp.box);
      return { w: fp.box.w, top: fp.box.top, bottom: fp.box.bottom, aff: sym.aff };
    },
  };

  window.MilSym = MilSym;
})();
