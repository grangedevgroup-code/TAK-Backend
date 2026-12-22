(function () {
  "use strict";

  // Draws ATAK's vehicle models from above at their real size, shaded so they look slightly raised off the map.

  const { PAINT, MODELS, GROUPS } = window.VehicleModels;

  // How far each shading step lightens or darkens a color, from 0 for none to 1 for white or black.
  const SHADE = { highlight: 0.22, edge: 0.42, leadingEdge: 0.14, trailingEdge: 0.2, panel: 0.12, outline: 0.55 };
  const SHADOW_COLOR = "rgba(0,0,0,0.34)";
  // A faint light rim drawn behind a palette model so dark models show on dark backgrounds.
  const SWATCH_RIM_COLOR = "rgba(255,255,255,0.35)";
  const SWATCH_RIM_PX = 2;
  const FULL_TURN_DEGREES = 360;
  const PROPELLER_COLOR = "rgba(15,15,18,0.78)";
  // The shadow falls this many meters per meter of model height, down and to the right of the screen.
  const SHADOW_PER_HEIGHT = 0.3;
  const SHADOW_ANGLE_DEGREES = 45;
  const OUTLINE_WEIGHT_PX = 2;
  const DEFAULT_TINT = "#ffffff";
  const CHANNEL_MAX = 255;
  const SWATCH_FILL = 0.9;

  const toRadians = (degrees) => (degrees * Math.PI) / 180;

  const BY_NAME = new Map(MODELS.map((m) => [m.name, m]));

  // ---- Colors ----

  // Reads #rrggbb or a CSS rgb() or rgba() color into its red, green and blue channels.
  function rgbOf(color) {
    const css = /rgba?\((\d+),\s*(\d+),\s*(\d+)/.exec(color);
    if (css) return [Number(css[1]), Number(css[2]), Number(css[3])];
    const n = parseInt(color.slice(1), 16);
    return [(n >> 16) & CHANNEL_MAX, (n >> 8) & CHANNEL_MAX, n & CHANNEL_MAX];
  }

  function hexOf(rgb) {
    const channel = (c) => Math.round(Math.min(CHANNEL_MAX, Math.max(0, c)));
    return "#" + rgb.map((c) => channel(c).toString(16).padStart(2, "0")).join("");
  }

  // Moves a color toward white for a positive amount or toward black for a negative one.
  function lighten(hex, amount) {
    const target = amount > 0 ? CHANNEL_MAX : 0;
    return hexOf(rgbOf(hex).map((c) => c + (target - c) * Math.abs(amount)));
  }

  // Multiplies a color by the tint, the way ATAK colors a model.
  function tinted(hex, tint) {
    const t = rgbOf(tint);
    return hexOf(rgbOf(hex).map((c, i) => (c * t[i]) / CHANNEL_MAX));
  }

  // ---- Paths in model meters, with the nose toward negative y ----

  function roundRect(path, x, y, w, h, r) {
    path.roundRect(x, y, w, h, Math.min(r, w / 2, h / 2));
    return path;
  }

  // A fuselage that rounds at the nose and narrows to the tail, from noseY to tailY.
  function fuselagePath(halfWidth, noseY, tailY, noseLength, tailLength, tailHalfWidth, pointed) {
    const p = new Path2D();
    const shoulder = noseY + noseLength;
    const taper = tailY - tailLength;
    const tip = pointed ? 0.15 : 0.6;
    p.moveTo(0, noseY);
    p.bezierCurveTo(halfWidth * tip, noseY, halfWidth, shoulder - noseLength * 0.4, halfWidth, shoulder);
    p.lineTo(halfWidth, taper);
    p.quadraticCurveTo(halfWidth, tailY - tailLength * 0.3, tailHalfWidth, tailY);
    p.lineTo(-tailHalfWidth, tailY);
    p.quadraticCurveTo(-halfWidth, tailY - tailLength * 0.3, -halfWidth, taper);
    p.lineTo(-halfWidth, shoulder);
    p.bezierCurveTo(-halfWidth, shoulder - noseLength * 0.4, -halfWidth * tip, noseY, 0, noseY);
    p.closePath();
    return p;
  }

  // A pair of wings or tail planes, each a four-cornered panel from the root to the tip.
  function panelPair(rootX, rootLeading, rootChord, tipX, tipLeading, tipChord) {
    const p = new Path2D();
    for (const side of [1, -1]) {
      p.moveTo(side * rootX, rootLeading);
      p.lineTo(side * tipX, tipLeading);
      p.lineTo(side * tipX, tipLeading + tipChord);
      p.lineTo(side * rootX, rootLeading + rootChord);
      p.closePath();
    }
    return p;
  }

  function ellipsePath(cx, cy, rx, ry) {
    const p = new Path2D();
    p.ellipse(cx, cy, rx, ry, 0, 0, Math.PI * 2);
    return p;
  }

  // ---- Shading ----

  // Shades a part like a rounded surface lit from the left, across its width.
  function acrossGradient(ctx, halfWidth, color, x = 0) {
    const g = ctx.createLinearGradient(x - halfWidth, 0, x + halfWidth, 0);
    g.addColorStop(0, lighten(color, -SHADE.edge * 0.6));
    g.addColorStop(0.32, lighten(color, SHADE.highlight));
    g.addColorStop(0.62, color);
    g.addColorStop(1, lighten(color, -SHADE.edge));
    return g;
  }

  // Shades a wing like an airfoil, lighter at the leading edge and darker at the trailing edge.
  function chordGradient(ctx, leading, trailing, color) {
    const g = ctx.createLinearGradient(0, leading, 0, trailing);
    g.addColorStop(0, lighten(color, SHADE.leadingEdge));
    g.addColorStop(0.35, color);
    g.addColorStop(1, lighten(color, -SHADE.trailingEdge));
    return g;
  }

  // Shades glass dark with a light streak, as a windshield catches the sky.
  function glassGradient(ctx, halfWidth, paint) {
    const g = ctx.createLinearGradient(-halfWidth, 0, halfWidth, 0);
    g.addColorStop(0, paint(PAINT.glass));
    g.addColorStop(0.32, paint(lighten(PAINT.glass, 0.42)));
    g.addColorStop(1, paint(PAINT.glass));
    return g;
  }

  function fill(ctx, path, style) {
    ctx.fillStyle = style;
    ctx.fill(path);
  }

  function edge(ctx, path, color, widthMeters) {
    ctx.strokeStyle = color;
    ctx.lineWidth = widthMeters;
    ctx.stroke(path);
  }

  // ---- Aircraft ----

  // Works out where an aircraft's wing, tail and fuselage sit, in meters from its center.
  function planeLayout(m) {
    const nose = -m.length / 2;
    const bodyHalf = (m.length * m.body) / 2;
    const half = m.span / 2;
    const wingLeading = nose + m.length * m.wing.at;
    const wingSweep = Math.tan(toRadians(m.wing.sweep));
    const tailLeading = nose + m.length * m.tail.at;
    const tailHalf = (m.span * m.tail.span) / 2;
    const tailSweep = Math.tan(toRadians(m.tail.sweep));
    return {
      nose,
      tailY: m.length / 2,
      bodyHalf,
      half,
      wing: {
        leading: wingLeading,
        root: m.length * m.wing.root,
        tip: m.length * m.wing.tip,
        tipLeading: wingLeading + (half - bodyHalf) * wingSweep,
      },
      tail: {
        leading: tailLeading,
        root: m.length * m.tail.root,
        tip: m.length * m.tail.tip,
        half: tailHalf,
        tipLeading: tailLeading + (tailHalf - bodyHalf) * tailSweep,
      },
    };
  }

  // Returns the leading edge of the wing at a distance out from the center, for placing engines.
  function wingLeadingAt(layout, x) {
    const w = layout.wing;
    const t = (x - layout.bodyHalf) / (layout.half - layout.bodyHalf);
    return w.leading + (w.tipLeading - w.leading) * t;
  }

  function planeParts(m) {
    const L = planeLayout(m);
    const pointed = m.canopy === "fighter";
    const tailHalfWidth = L.bodyHalf * (m.booms ? 0.5 : 0.18);
    const body = fuselagePath(
      L.bodyHalf,
      L.nose,
      L.tailY,
      m.length * m.nose,
      m.length * m.tailCone,
      tailHalfWidth,
      pointed,
    );
    const wings = panelPair(L.bodyHalf * 0.9, L.wing.leading, L.wing.root, L.half, L.wing.tipLeading, L.wing.tip);
    const tail = panelPair(L.bodyHalf * 0.5, L.tail.leading, L.tail.root, L.tail.half, L.tail.tipLeading, L.tail.tip);
    const booms = new Path2D();
    if (m.booms) {
      const boomHalf = L.bodyHalf * 0.35;
      for (const side of [1, -1]) {
        roundRect(booms, side * m.booms - boomHalf, L.wing.leading, boomHalf * 2, L.tailY - L.wing.leading, boomHalf);
      }
    }
    return { L, body, wings, tail, booms };
  }

  // Adds one propeller nacelle and its blade disc, seen edge on, at a point along the wing.
  function addPropEngine(nacelles, props, m, x, leading) {
    const length = Math.max(1, m.length * 0.15);
    const halfWidth = Math.max(0.35, length * 0.13);
    roundRect(nacelles, x - halfWidth, leading - length * 0.4, halfWidth * 2, length, halfWidth);
    const prop = Math.max(1.6, m.span * 0.1) / 2;
    props.rect(x - prop, leading - length * 0.42, prop * 2, Math.max(0.12, prop * 0.06));
  }

  // The engines hung under the wings or on the rear fuselage, and the propellers.
  function engineParts(m, L) {
    const nacelles = new Path2D();
    const props = new Path2D();
    const jetLength = Math.min(6.5, Math.max(1.2, m.length * 0.1));
    const jetHalf = jetLength * 0.2;
    for (const e of m.engines || []) {
      const x = L.half * e.at;
      const leading = wingLeadingAt(L, x);
      for (const side of [1, -1]) {
        if (e.kind === "prop") {
          addPropEngine(nacelles, props, m, side * x, leading);
          continue;
        }
        const offsets = e.kind === "pair" ? [-0.7, 0.7] : [0];
        for (const o of offsets) {
          const cx = side * x + o * jetHalf * 2.2;
          roundRect(nacelles, cx - jetHalf, leading - jetLength * 0.55, jetHalf * 2, jetLength, jetHalf * 0.8);
        }
      }
    }
    if (m.rearEngines) {
      const r = m.rearEngines;
      const y = L.nose + m.length * r.at;
      const xs = r.count === 3 ? [-r.offset, 0, r.offset] : [-r.offset, r.offset];
      for (const x of xs) roundRect(nacelles, x - jetHalf * 1.1, y, jetHalf * 2.2, jetLength * 0.9, jetHalf);
    }
    if (m.tailEngine) roundRect(nacelles, -jetHalf, L.tail.leading - jetLength * 0.5, jetHalf * 2, jetLength, jetHalf);
    if (m.nosePropeller) {
      const prop = m.span * 0.07;
      props.rect(-prop, L.nose - 0.15, prop * 2, 0.16);
    }
    if (m.pusher) {
      const prop = m.span * 0.06;
      props.rect(-prop, L.tailY - 0.05, prop * 2, 0.12);
    }
    return { nacelles, props };
  }

  function drawPlane(ctx, m, paint) {
    const { L, body, wings, tail, booms } = planeParts(m);
    const { nacelles, props } = engineParts(m, L);
    const bodyColor = paint(m.colors.body);
    const wingColor = paint(m.colors.wing || lighten(m.colors.body, -SHADE.panel * 0.5));
    const lineWidth = Math.max(0.04, m.length * 0.004);
    const outlineColor = lighten(bodyColor, -SHADE.outline);
    const drawWings = () => {
      fill(ctx, wings, chordGradient(ctx, L.wing.leading, L.wing.tipLeading + L.wing.root, wingColor));
      edge(ctx, wings, outlineColor, lineWidth);
    };
    const drawTail = () => {
      fill(ctx, tail, chordGradient(ctx, L.tail.leading, L.tail.tipLeading + L.tail.root, wingColor));
      edge(ctx, tail, outlineColor, lineWidth);
    };
    if (!m.wing.high) drawWings();
    if (!m.tail.high) drawTail();
    fill(ctx, nacelles, acrossGradient(ctx, m.length * 0.03, lighten(bodyColor, -SHADE.panel)));
    edge(ctx, nacelles, outlineColor, lineWidth);
    if (m.booms) {
      fill(ctx, booms, wingColor);
      edge(ctx, booms, outlineColor, lineWidth);
    }
    fill(ctx, body, acrossGradient(ctx, L.bodyHalf, bodyColor));
    edge(ctx, body, outlineColor, lineWidth);
    if (m.hump) drawHump(ctx, m, L, bodyColor);
    if (m.colors.stripe) {
      ctx.fillStyle = paint(m.colors.stripe);
      ctx.fillRect(-L.bodyHalf * 0.12, L.nose + m.length * 0.15, L.bodyHalf * 0.24, m.length * 0.62);
    }
    drawFins(ctx, m, L, paint, outlineColor, lineWidth);
    if (m.wing.high) drawWings();
    if (m.tail.high) drawTail();
    drawCanopy(ctx, m, L, paint);
    ctx.fillStyle = PROPELLER_COLOR;
    ctx.fill(props);
  }

  // The raised upper deck behind a jumbo jet's cockpit.
  function drawHump(ctx, m, L, bodyColor) {
    const half = L.bodyHalf * 0.62;
    const end = L.nose + m.length * m.hump;
    const hump = fuselagePath(
      half,
      L.nose + m.length * 0.02,
      end,
      m.length * 0.08,
      m.length * 0.06,
      L.bodyHalf * 0.3,
      false,
    );
    fill(ctx, hump, acrossGradient(ctx, half, lighten(bodyColor, SHADE.panel * 0.5)));
  }

  // The vertical fins, which look like thin raised strips from above.
  function finPositions(m, L) {
    if (m.fins === 2 && m.finsAtTips) return [L.tail.half * 0.96, -L.tail.half * 0.96];
    if (m.fins === 2) return [L.bodyHalf * 0.75, -L.bodyHalf * 0.75];
    if (m.booms) return [m.booms, -m.booms];
    return [0];
  }

  function drawFins(ctx, m, L, paint, outlineColor, lineWidth) {
    const finColor = paint(m.colors.accent || lighten(m.colors.body, -SHADE.panel));
    const finLength = L.tail.root * 1.3;
    const finWidth = Math.max(0.12, L.bodyHalf * 0.22);
    for (const x of finPositions(m, L)) {
      const fin = roundRect(
        new Path2D(),
        x - finWidth / 2,
        L.tail.leading - finLength * 0.35,
        finWidth,
        finLength,
        finWidth / 2,
      );
      fill(ctx, fin, acrossGradient(ctx, finWidth, finColor, x));
      edge(ctx, fin, outlineColor, lineWidth * 0.7);
    }
  }

  function drawCanopy(ctx, m, L, paint) {
    if (m.canopy === "none") return;
    ctx.fillStyle = glassGradient(ctx, L.bodyHalf, paint);
    if (m.canopy === "fighter") {
      const length = Math.max(0.8, m.length * 0.13);
      ctx.fill(ellipsePath(0, L.nose + m.length * 0.2, L.bodyHalf * 0.55, length / 2));
      return;
    }
    const y = L.nose + m.length * m.nose * 0.55;
    const step = m.length * 0.012;
    const windshield = new Path2D();
    windshield.moveTo(-L.bodyHalf * 0.7, y + step);
    windshield.quadraticCurveTo(0, y - step, L.bodyHalf * 0.7, y + step);
    windshield.lineTo(L.bodyHalf * 0.55, y + step * 2.5);
    windshield.quadraticCurveTo(0, y + step * 1.5, -L.bodyHalf * 0.55, y + step * 2.5);
    windshield.closePath();
    ctx.fill(windshield);
  }

  function planeSilhouette(m) {
    const { body, wings, tail, booms, L } = planeParts(m);
    const p = new Path2D();
    for (const part of [wings, tail, body, booms, engineParts(m, L).nacelles]) p.addPath(part);
    return p;
  }

  // The F-117's faceted arrowhead seen from above.
  function stealthPath(m) {
    const n = -m.length / 2;
    const half = m.span / 2;
    const corners = [
      [1, 0.72],
      [0.72, 0.8],
      [0.42, 0.74],
      [0.5, 1],
      [0.2, 0.86],
    ];
    const p = new Path2D();
    p.moveTo(0, n);
    for (const [x, y] of corners) p.lineTo(half * x, n + m.length * y);
    for (const [x, y] of corners.slice().reverse()) p.lineTo(-half * x, n + m.length * y);
    p.closePath();
    return p;
  }

  function drawStealth(ctx, m, paint) {
    const shape = stealthPath(m);
    const color = paint(m.colors.body);
    fill(ctx, shape, acrossGradient(ctx, m.span / 2, lighten(color, 0.12)));
    ctx.strokeStyle = lighten(color, 0.3);
    ctx.lineWidth = m.length * 0.004;
    ctx.beginPath();
    ctx.moveTo(0, -m.length / 2);
    ctx.lineTo(0, m.length * 0.36);
    ctx.stroke();
    edge(ctx, shape, lighten(color, -0.5), m.length * 0.005);
    ctx.fillStyle = paint(lighten(PAINT.glass, 0.25));
    ctx.fill(ellipsePath(0, -m.length * 0.3, m.span * 0.04, m.length * 0.06));
  }

  // ---- Helicopters ----

  function heliParts(m) {
    const nose = -m.length / 2;
    const bodyLength = m.length * (1 - m.boom);
    const bodyHalf = (m.length * m.body) / 2;
    const body = m.tandem
      ? roundRect(new Path2D(), -bodyHalf, nose, bodyHalf * 2, m.length, bodyHalf * 0.9)
      : fuselagePath(bodyHalf, nose, nose + bodyLength, bodyLength * 0.28, bodyLength * 0.3, bodyHalf * 0.4, false);
    const boom = new Path2D();
    const boomHalf = Math.max(0.12, bodyHalf * 0.18);
    if (!m.tandem) {
      boom.moveTo(-boomHalf * 1.6, nose + bodyLength * 0.85);
      boom.lineTo(boomHalf * 1.6, nose + bodyLength * 0.85);
      boom.lineTo(boomHalf, m.length / 2);
      boom.lineTo(-boomHalf, m.length / 2);
      boom.closePath();
      roundRect(boom, -bodyHalf * 0.9, m.length / 2 - m.length * 0.1, bodyHalf * 1.8, m.length * 0.04, 0.1);
    }
    const stubs = new Path2D();
    if (m.stubs) roundRect(stubs, -m.stubs / 2, nose + bodyLength * 0.45, m.stubs, m.length * 0.07, 0.15);
    return { nose, body, boom, stubs, bodyHalf, bodyLength };
  }

  // The hubs the main rotors turn around, one for most helicopters and two for tandem ones.
  function rotorHubs(m, parts) {
    if (m.tandem) return [parts.nose + m.length * 0.12, m.length / 2 - m.length * 0.1];
    return [parts.nose + parts.bodyLength * 0.42];
  }

  function bladeWidthOf(radius) {
    return Math.max(0.18, radius * 0.07);
  }

  // The blades of a stopped rotor, the first pointing out to the side, as a parked helicopter is seen from above.
  function rotorPath(cx, cy, radius, blades, phaseDegrees) {
    const width = bladeWidthOf(radius);
    const blade = roundRect(new Path2D(), 0, -width / 2, radius, width, width / 2);
    const p = new Path2D();
    for (let i = 0; i < blades; i++) {
      const bladeDegrees = phaseDegrees + (i * FULL_TURN_DEGREES) / blades;
      p.addPath(blade, new DOMMatrix().translate(cx, cy).rotate(bladeDegrees));
    }
    return p;
  }

  // The phase of each rotor in degrees, the second of a tandem pair turned half a blade so the blades interleave.
  function rotorPhase(m, index) {
    return (index * FULL_TURN_DEGREES) / (2 * m.blades);
  }

  function drawRotor(ctx, cx, cy, radius, blades, paint, phaseDegrees) {
    const bladeWidth = bladeWidthOf(radius);
    const path = rotorPath(cx, cy, radius, blades, phaseDegrees);
    fill(ctx, path, paint(PAINT.black));
    edge(ctx, path, paint(lighten(PAINT.black, SHADE.highlight)), bladeWidth * 0.2);
    ctx.fillStyle = paint(PAINT.darkGray);
    ctx.fill(ellipsePath(cx, cy, bladeWidth * 1.4, bladeWidth * 1.4));
  }

  function drawHeli(ctx, m, paint) {
    const parts = heliParts(m);
    const color = paint(m.colors.body);
    const outlineColor = lighten(color, -SHADE.outline);
    const lineWidth = Math.max(0.03, m.length * 0.004);
    fill(ctx, parts.stubs, paint(lighten(m.colors.body, -SHADE.panel)));
    fill(ctx, parts.boom, acrossGradient(ctx, parts.bodyHalf * 0.3, color));
    edge(ctx, parts.boom, outlineColor, lineWidth);
    fill(ctx, parts.body, acrossGradient(ctx, parts.bodyHalf, color));
    edge(ctx, parts.body, outlineColor, lineWidth);
    if (m.colors.accent) {
      ctx.fillStyle = paint(m.colors.accent);
      ctx.fillRect(-parts.bodyHalf * 0.9, parts.nose + parts.bodyLength * 0.62, parts.bodyHalf * 1.8, m.length * 0.03);
    }
    ctx.fillStyle = glassGradient(ctx, parts.bodyHalf, paint);
    ctx.fill(ellipsePath(0, parts.nose + m.length * 0.07, parts.bodyHalf * 0.78, m.length * 0.06));
    const radius = m.span / 2;
    rotorHubs(m, parts).forEach((y, i) => drawRotor(ctx, 0, y, radius, m.blades, paint, rotorPhase(m, i)));
    if (!m.tandem) {
      const tailRotor = Math.max(0.5, m.span * 0.1);
      const width = Math.max(0.1, m.length * 0.012);
      ctx.fillStyle = paint(PAINT.black);
      ctx.fillRect(parts.bodyHalf * 0.2, m.length / 2 - tailRotor - m.length * 0.02, width, tailRotor * 2);
    }
  }

  function heliSilhouette(m) {
    const parts = heliParts(m);
    const p = new Path2D();
    for (const part of [parts.body, parts.boom, parts.stubs]) p.addPath(part);
    return p;
  }

  function heliOutline(m) {
    const parts = heliParts(m);
    const p = heliSilhouette(m);
    rotorHubs(m, parts).forEach((y, i) => p.addPath(rotorPath(0, y, m.span / 2, m.blades, rotorPhase(m, i))));
    return p;
  }

  // ---- The CV-22 tiltrotor ----

  function tiltrotorParts(m) {
    const bodyHalf = m.length * 0.075;
    const body = fuselagePath(
      bodyHalf,
      -m.length / 2,
      m.length / 2,
      m.length * 0.14,
      m.length * 0.3,
      bodyHalf * 0.3,
      false,
    );
    const wingY = -m.length * 0.08;
    const wingHalf = (m.span - m.rotor) / 2;
    const wing = roundRect(new Path2D(), -wingHalf, wingY, wingHalf * 2, m.length * 0.13, 0.3);
    const tail = roundRect(new Path2D(), -m.length * 0.17, m.length * 0.36, m.length * 0.34, m.length * 0.07, 0.2);
    const nacelles = new Path2D();
    for (const side of [1, -1]) roundRect(nacelles, side * wingHalf - 0.55, wingY - 1.6, 1.1, 4.4, 0.5);
    return { body, wing, tail, nacelles, wingHalf, wingY, bodyHalf };
  }

  function drawTiltrotor(ctx, m, paint) {
    const t = tiltrotorParts(m);
    const color = paint(m.colors.body);
    const outlineColor = lighten(color, -SHADE.outline);
    fill(ctx, t.tail, chordGradient(ctx, m.length * 0.36, m.length * 0.43, color));
    fill(ctx, t.body, acrossGradient(ctx, t.bodyHalf, color));
    edge(ctx, t.body, outlineColor, 0.06);
    fill(ctx, t.wing, chordGradient(ctx, t.wingY, t.wingY + m.length * 0.13, color));
    edge(ctx, t.wing, outlineColor, 0.06);
    fill(ctx, t.nacelles, acrossGradient(ctx, 0.6, lighten(color, -SHADE.panel)));
    ctx.fillStyle = glassGradient(ctx, t.bodyHalf, paint);
    ctx.fill(ellipsePath(0, -m.length * 0.4, t.bodyHalf * 0.7, m.length * 0.05));
    for (const side of [1, -1]) drawRotor(ctx, side * t.wingHalf, t.wingY - 1.4, m.rotor / 2, 3, paint, 30);
  }

  function tiltrotorSilhouette(m) {
    const t = tiltrotorParts(m);
    const p = new Path2D();
    for (const part of [t.body, t.wing, t.tail, t.nacelles]) p.addPath(part);
    return p;
  }

  // ---- Ground vehicles ----

  // Where the glass and roof fall along a car's length for each body style, as fractions from the front.
  const CAR_ROOFS = {
    sedan: { windshield: 0.3, roof: 0.42, rear: 0.74, end: 0.84 },
    limo: { windshield: 0.24, roof: 0.33, rear: 0.82, end: 0.88 },
    suv: { windshield: 0.24, roof: 0.34, rear: 0.94, end: 0.97 },
    van: { windshield: 0.12, roof: 0.2, rear: 0.97, end: 0.99 },
    pickup: { windshield: 0.26, roof: 0.36, rear: 0.55, end: 0.58 },
    hmmwv: { windshield: 0.3, roof: 0.4, rear: 0.78, end: 0.8 },
  };
  // Where a truck's cab ends, as a fraction of its length from the front.
  const CAB_LENGTH = { box: 0.24, ladder: 0.2, cargo: 0.24, tanker: 0.2, bus: 0.04 };
  // Where the axles sit, as fractions of the length from the front.
  const AXLES = {
    car: [0.17, 0.8],
    truck: [0.14, 0.68, 0.84],
    bus: [0.2, 0.78],
    stryker: [0.16, 0.38, 0.62, 0.84],
    buggy: [0.15, 0.85],
  };
  const RIB_SPACING_METERS = 0.9;
  const RUNG_SPACING_METERS = 0.45;
  const TRACK_LINK_METERS = 0.35;

  function axlesFor(style) {
    if (style === "bus") return AXLES.bus;
    if (style in CAB_LENGTH) return AXLES.truck;
    return AXLES.car;
  }

  function drawWheels(ctx, m, axles, paint) {
    const tireLength = Math.min(1.2, m.length * 0.15);
    const tireWidth = Math.min(0.5, m.span * 0.16);
    ctx.fillStyle = paint(PAINT.tire);
    for (const a of axles) {
      const y = -m.length / 2 + m.length * a;
      for (const side of [1, -1]) {
        const x = side * (m.span / 2 - tireWidth * 0.35);
        ctx.beginPath();
        ctx.roundRect(x - tireWidth / 2, y - tireLength / 2, tireWidth, tireLength, tireWidth * 0.3);
        ctx.fill();
      }
    }
  }

  function bodyPath(m, inset = 0) {
    const w = m.span - inset * 2;
    return roundRect(new Path2D(), -w / 2, -m.length / 2 + inset, w, m.length - inset * 2, Math.min(0.5, w * 0.2));
  }

  // A car body with its windshield, roof and rear window, lit from the left.
  function drawCarBody(ctx, m, paint) {
    const front = -m.length / 2;
    const r = CAR_ROOFS[m.style] || CAR_ROOFS.sedan;
    const half = m.span / 2;
    const color = paint(m.colors.body);
    const body = bodyPath(m);
    fill(ctx, body, acrossGradient(ctx, half, color));
    edge(ctx, body, lighten(color, -SHADE.outline), 0.04);
    const inset = m.span * 0.12;
    const glass = roundRect(
      new Path2D(),
      -half + inset,
      front + m.length * r.windshield,
      m.span - inset * 2,
      m.length * (r.end - r.windshield),
      0.2,
    );
    fill(ctx, glass, glassGradient(ctx, half, paint));
    const roofColor = paint(m.colors.roof || lighten(m.colors.body, SHADE.panel * 0.4));
    const roofWidth = m.span - inset * 2.4;
    const roof = roundRect(
      new Path2D(),
      -roofWidth / 2,
      front + m.length * r.roof,
      roofWidth,
      m.length * (r.rear - r.roof),
      0.18,
    );
    fill(ctx, roof, acrossGradient(ctx, half - inset, roofColor));
    if (m.style === "pickup") {
      const bedWidth = m.span - inset * 1.4;
      const bed = roundRect(new Path2D(), -bedWidth / 2, front + m.length * 0.62, bedWidth, m.length * 0.34, 0.1);
      fill(ctx, bed, paint(lighten(m.colors.body, -0.45)));
    }
    if (m.style === "hmmwv") {
      const ringY = front + m.length * 0.55;
      ctx.strokeStyle = paint(lighten(m.colors.body, -0.5));
      ctx.lineWidth = 0.12;
      ctx.stroke(ellipsePath(0, ringY, m.span * 0.22, m.span * 0.22));
      ctx.fillStyle = paint(lighten(m.colors.body, -0.3));
      ctx.fill(ellipsePath(0, ringY, m.span * 0.12, m.span * 0.12));
    }
    if (m.camo) drawCamo(ctx, m, paint);
  }

  // Fixed darker patches for a camouflaged body, as fractions of its width and length.
  const CAMO_PATCHES = [
    [-0.25, -0.3, 0.2, 0.08],
    [0.2, -0.05, 0.18, 0.1],
    [-0.15, 0.22, 0.22, 0.07],
    [0.18, 0.36, 0.14, 0.06],
  ];

  function drawCamo(ctx, m, paint) {
    ctx.fillStyle = paint(lighten(m.colors.body, -0.45));
    for (const [x, y, rx, ry] of CAMO_PATCHES)
      ctx.fill(ellipsePath(x * m.span, y * m.length, rx * m.span, ry * m.length));
  }

  function crossLines(ctx, fromY, toY, spacing, halfWidth) {
    for (let y = fromY; y < toY; y += spacing) {
      ctx.beginPath();
      ctx.moveTo(-halfWidth, y);
      ctx.lineTo(halfWidth, y);
      ctx.stroke();
    }
  }

  // The part of a truck behind its cab: a tank, a covered cargo bed or a closed box.
  function drawTruckBack(ctx, m, from, paint, outlineColor) {
    const half = (m.span / 2) * 0.94;
    const back = roundRect(new Path2D(), -half, from + 0.15, half * 2, m.length / 2 - from - 0.3, 0.15);
    let shade = SHADE.panel * 0.6;
    if (m.style === "tanker") shade = SHADE.panel;
    if (m.style === "cargo") shade = -SHADE.panel;
    fill(ctx, back, acrossGradient(ctx, half, paint(lighten(m.colors.body, shade))));
    edge(ctx, back, outlineColor, 0.04);
    if (m.style === "cargo") {
      ctx.strokeStyle = paint(lighten(m.colors.body, -0.35));
      ctx.lineWidth = 0.07;
      crossLines(ctx, from + 0.8, m.length / 2 - 0.3, RIB_SPACING_METERS, half);
    }
    if (m.style === "ladder") drawLadder(ctx, m, from, paint);
    if (m.colors.stripe) {
      ctx.fillStyle = paint(m.colors.stripe);
      ctx.fillRect(-half, from + m.length * 0.3, half * 2, m.length * 0.05);
    }
  }

  // A truck or bus body: a cab at the front and a long box, tank, ladder or covered bed behind it.
  function drawTruckBody(ctx, m, paint) {
    const front = -m.length / 2;
    const half = m.span / 2;
    const color = paint(m.colors.body);
    const outlineColor = lighten(color, -SHADE.outline);
    const body = bodyPath(m);
    fill(ctx, body, acrossGradient(ctx, half, color));
    edge(ctx, body, outlineColor, 0.05);
    const glass = roundRect(
      new Path2D(),
      -half * 0.82,
      front + m.length * 0.02,
      m.span * 0.82,
      Math.max(0.35, m.length * 0.05),
      0.12,
    );
    fill(ctx, glass, glassGradient(ctx, half, paint));
    if (m.style !== "bus") {
      drawTruckBack(ctx, m, front + CAB_LENGTH[m.style] * m.length, paint, outlineColor);
      return;
    }
    ctx.fillStyle = paint(lighten(m.colors.body, -0.3));
    for (let y = front + m.length * 0.15; y < m.length / 2 - m.length * 0.1; y += m.length * 0.25) {
      ctx.fillRect(-half * 0.45, y, m.span * 0.45, m.length * 0.09);
    }
  }

  function drawLadder(ctx, m, from, paint) {
    const railX = m.span * 0.16;
    ctx.fillStyle = paint(PAINT.silver);
    ctx.fillRect(-railX - 0.08, from, 0.16, m.length / 2 - from);
    ctx.fillRect(railX - 0.08, from, 0.16, m.length / 2 - from);
    for (let y = from + 0.3; y < m.length / 2; y += RUNG_SPACING_METERS) ctx.fillRect(-railX, y, railX * 2, 0.07);
  }

  function drawLights(ctx, m, y, paint) {
    const half = m.span * 0.32;
    ctx.fillStyle = paint(PAINT.lightRed);
    ctx.fillRect(-half, y, half, 0.22);
    ctx.fillStyle = paint(PAINT.lightBlue);
    ctx.fillRect(0, y, half, 0.22);
  }

  function drawTracks(ctx, m, hullFront, hullLength, trackWidth, paint) {
    const rear = hullFront + hullLength;
    const lefts = [m.span / 2 - trackWidth, -m.span / 2];
    ctx.fillStyle = paint(PAINT.tire);
    for (const x of lefts) {
      ctx.beginPath();
      ctx.roundRect(x, hullFront, trackWidth, hullLength, 0.25);
      ctx.fill();
    }
    ctx.strokeStyle = paint(lighten(PAINT.tire, 0.25));
    ctx.lineWidth = 0.05;
    for (const x of lefts) {
      for (let y = hullFront + 0.2; y < rear; y += TRACK_LINK_METERS) {
        ctx.beginPath();
        ctx.moveTo(x, y);
        ctx.lineTo(x + trackWidth, y);
        ctx.stroke();
      }
    }
  }

  function drawTurret(ctx, m, hullHalf, turretY, paint, outlineColor) {
    const corners = [
      [-0.6, -1.2],
      [0.6, -1.2],
      [0.85, 0.2],
      [0.85, 1.9],
      [-0.85, 1.9],
      [-0.85, 0.2],
    ];
    const turret = new Path2D();
    for (const [x, dy] of corners) turret.lineTo(hullHalf * x, turretY + dy);
    turret.closePath();
    ctx.fillStyle = paint(lighten(m.colors.body, -SHADE.panel));
    ctx.fillRect(-0.09, -m.length / 2, 0.18, turretY - 1.2 + m.length / 2);
    fill(ctx, turret, acrossGradient(ctx, hullHalf * 0.85, paint(lighten(m.colors.body, SHADE.panel * 0.5))));
    edge(ctx, turret, outlineColor, 0.05);
    ctx.fillStyle = paint(lighten(m.colors.body, -0.35));
    ctx.fill(ellipsePath(hullHalf * 0.4, turretY + 0.6, 0.32, 0.32));
    ctx.fill(ellipsePath(-hullHalf * 0.4, turretY + 0.8, 0.28, 0.28));
  }

  // A tracked vehicle: two tracks, a hull and, for a tank, a turret with its gun past the front.
  function drawTracked(ctx, m, paint) {
    const color = paint(m.colors.body);
    const outlineColor = lighten(color, -SHADE.outline);
    const hullLength = m.style === "tank" ? m.length * 0.81 : m.length;
    const hullFront = m.length / 2 - hullLength;
    const trackWidth = m.span * 0.18;
    drawTracks(ctx, m, hullFront, hullLength, trackWidth, paint);
    const hullHalf = m.span / 2 - trackWidth * 0.8;
    const hull = roundRect(new Path2D(), -hullHalf, hullFront + 0.1, hullHalf * 2, hullLength - 0.2, 0.25);
    fill(ctx, hull, acrossGradient(ctx, hullHalf, color));
    edge(ctx, hull, outlineColor, 0.05);
    if (m.style === "tank") {
      drawTurret(ctx, m, hullHalf, hullFront + hullLength * 0.45, paint, outlineColor);
      return;
    }
    ctx.fillStyle = paint(lighten(m.colors.body, -0.3));
    ctx.fill(ellipsePath(-hullHalf * 0.4, hullFront + hullLength * 0.25, 0.3, 0.3));
    ctx.fillRect(-hullHalf * 0.6, hullFront + hullLength * 0.55, hullHalf * 1.2, hullLength * 0.25);
  }

  function drawStryker(ctx, m, paint) {
    drawWheels(ctx, m, AXLES.stryker, paint);
    const color = paint(m.colors.body);
    const half = m.span / 2 - m.span * 0.06;
    const front = -m.length / 2;
    const hull = new Path2D();
    hull.moveTo(-half * 0.7, front);
    hull.lineTo(half * 0.7, front);
    hull.lineTo(half, front + m.length * 0.18);
    hull.lineTo(half, m.length / 2);
    hull.lineTo(-half, m.length / 2);
    hull.lineTo(-half, front + m.length * 0.18);
    hull.closePath();
    fill(ctx, hull, acrossGradient(ctx, half, color));
    edge(ctx, hull, lighten(color, -SHADE.outline), 0.05);
    ctx.fillStyle = paint(lighten(m.colors.body, -0.3));
    ctx.fillRect(-0.45, front + m.length * 0.38, 0.9, 0.9);
    ctx.fillRect(-0.05, front + m.length * 0.12, 0.1, m.length * 0.27);
  }

  // An open buggy: a tube roll cage over seats, with the wheels outside the frame.
  function drawBuggy(ctx, m, paint) {
    drawWheels(ctx, m, AXLES.buggy, paint);
    const color = paint(m.colors.body);
    const half = m.span * 0.36;
    const front = -m.length / 2;
    const floor = roundRect(new Path2D(), -half, front + m.length * 0.08, half * 2, m.length * 0.84, 0.2);
    fill(ctx, floor, paint(lighten(m.colors.body, -0.35)));
    ctx.fillStyle = paint(PAINT.black);
    for (const x of [-half * 0.45, half * 0.45])
      ctx.fill(ellipsePath(x, front + m.length * 0.5, half * 0.32, m.length * 0.1));
    const cage = new Path2D();
    cage.roundRect(-half * 0.95, front + m.length * 0.3, half * 1.9, m.length * 0.5, 0.15);
    cage.moveTo(-half * 0.95, front + m.length * 0.55);
    cage.lineTo(half * 0.95, front + m.length * 0.55);
    edge(ctx, cage, color, Math.max(0.07, m.span * 0.045));
    const hood = roundRect(new Path2D(), -half * 0.8, front + m.length * 0.06, half * 1.6, m.length * 0.2, 0.15);
    fill(ctx, hood, acrossGradient(ctx, half, color));
  }

  function drawCar(ctx, m, paint) {
    if (m.style === "tank" || m.style === "apc") return drawTracked(ctx, m, paint);
    if (m.style === "stryker") return drawStryker(ctx, m, paint);
    if (m.style === "buggy") return drawBuggy(ctx, m, paint);
    const truck = m.style in CAB_LENGTH;
    drawWheels(ctx, m, axlesFor(m.style), paint);
    if (truck) drawTruckBody(ctx, m, paint);
    else drawCarBody(ctx, m, paint);
    const lightsAt = truck ? 0.1 : 0.45;
    if (m.lights) drawLights(ctx, m, -m.length / 2 + m.length * lightsAt, paint);
  }

  function carSilhouette(m) {
    if (m.style !== "tank") return bodyPath(m);
    const hullLength = m.length * 0.81;
    const p = new Path2D();
    p.addPath(
      bodyPath({ length: hullLength, span: m.span }),
      new DOMMatrix().translate(0, (m.length - hullLength) / 2),
    );
    p.rect(-0.09, -m.length / 2, 0.18, m.length * 0.3);
    return p;
  }

  // ---- Boats ----

  function hullPath(m, inset = 0) {
    const half = m.span / 2 - inset;
    const bow = -m.length / 2 + inset;
    const stern = m.length / 2 - inset;
    const widest = bow + m.length * 0.55;
    const p = new Path2D();
    p.moveTo(0, bow);
    p.bezierCurveTo(half * 0.55, bow + m.length * 0.05, half, bow + m.length * 0.3, half, widest);
    p.lineTo(half * 0.92, stern);
    p.lineTo(-half * 0.92, stern);
    p.lineTo(-half, widest);
    p.bezierCurveTo(-half, bow + m.length * 0.3, -half * 0.55, bow + m.length * 0.05, 0, bow);
    p.closePath();
    return p;
  }

  function drawCabin(ctx, m, paint, outlineColor) {
    const [from, to] = m.cabin;
    const half = m.span * 0.3;
    const top = -m.length / 2 + m.length * from;
    const cabin = roundRect(new Path2D(), -half, top, half * 2, m.length * (to - from), 0.3);
    fill(ctx, cabin, acrossGradient(ctx, half, paint(lighten(m.colors.body, SHADE.panel * 1.5))));
    edge(ctx, cabin, outlineColor, 0.04);
    const glass = roundRect(new Path2D(), -half * 0.85, top + 0.1, half * 1.7, Math.max(0.3, m.length * 0.03), 0.1);
    fill(ctx, glass, glassGradient(ctx, half, paint));
  }

  function drawBoat(ctx, m, paint) {
    const color = paint(m.colors.body);
    const outlineColor = lighten(color, -0.5);
    const hull = hullPath(m);
    if (m.inflatable || m.tubes) {
      fill(ctx, hull, acrossGradient(ctx, m.span / 2, paint(PAINT.rubber)));
      fill(ctx, hullPath(m, m.span * 0.17), paint(m.colors.deck));
      edge(ctx, hull, outlineColor, 0.05);
    } else {
      fill(ctx, hull, acrossGradient(ctx, m.span / 2, color));
      edge(ctx, hull, outlineColor, 0.06);
      fill(ctx, hullPath(m, m.span * 0.1), acrossGradient(ctx, m.span / 2, paint(m.colors.deck)));
    }
    if (m.cabin) drawCabin(ctx, m, paint, outlineColor);
    const engines = m.inflatable ? [0] : [-m.span * 0.22, 0, m.span * 0.22];
    ctx.fillStyle = paint(PAINT.black);
    for (const x of engines) ctx.fillRect(x - 0.22, m.length / 2 - 0.15, 0.44, 0.75);
  }

  function bagPath(m) {
    return roundRect(new Path2D(), -m.length / 2, -m.span / 2, m.length, m.span, m.length * 0.3);
  }

  function drawBag(ctx, m, paint) {
    fill(ctx, bagPath(m), acrossGradient(ctx, m.length / 2, paint(m.colors.body)));
    ctx.strokeStyle = paint(PAINT.rope);
    ctx.lineWidth = m.length * 0.03;
    ctx.beginPath();
    ctx.moveTo(-m.length * 0.42, m.span * 0.05);
    ctx.bezierCurveTo(-m.length * 0.1, -m.span * 0.35, m.length * 0.2, -m.span * 0.1, m.length * 0.45, -m.span * 0.2);
    ctx.stroke();
  }

  // ---- Drawing ----

  const DRAWERS = {
    plane: { draw: drawPlane, silhouette: planeSilhouette },
    stealth: { draw: drawStealth, silhouette: stealthPath },
    heli: { draw: drawHeli, silhouette: heliSilhouette, outline: heliOutline },
    tiltrotor: { draw: drawTiltrotor, silhouette: tiltrotorSilhouette },
    car: { draw: drawCar, silhouette: carSilhouette },
    boat: { draw: drawBoat, silhouette: (m) => hullPath(m) },
    bag: { draw: drawBag, silhouette: bagPath },
  };

  // Draws a model's shadow, offset on the screen so the light comes from the same side whatever its heading.
  function drawShadow(ctx, m, x, y, pxPerMeter, heading) {
    const reach = m.height * SHADOW_PER_HEIGHT * pxPerMeter;
    const angle = toRadians(SHADOW_ANGLE_DEGREES);
    ctx.save();
    ctx.translate(x + reach * Math.cos(angle), y + reach * Math.sin(angle));
    ctx.rotate(heading);
    ctx.scale(pxPerMeter, pxPerMeter);
    ctx.fillStyle = SHADOW_COLOR;
    ctx.fill(DRAWERS[m.kind].silhouette(m));
    ctx.restore();
  }

  function drawOutline(ctx, m, pxPerMeter, o) {
    const drawer = DRAWERS[m.kind];
    ctx.strokeStyle = o.stroke || o.tint || DEFAULT_TINT;
    ctx.lineWidth = (o.weight || OUTLINE_WEIGHT_PX) / pxPerMeter;
    ctx.lineJoin = "round";
    ctx.stroke((drawer.outline || drawer.silhouette)(m));
  }

  // Returns how far a model reaches from its center in any direction, rotors included, in meters.
  function reachMeters(m) {
    let along = m.length / 2;
    if (m.kind === "heli") {
      const hubs = rotorHubs(m, heliParts(m));
      along = Math.max(along, ...hubs.map((y) => Math.abs(y) + m.span / 2));
    }
    return Math.max(along, m.span / 2);
  }

  const Vehicles = {
    groups: GROUPS,
    list(group) {
      return MODELS.filter((m) => m.group === group);
    },
    find(name) {
      return BY_NAME.get(name) || null;
    },
    // Draws a model centered on x and y with its nose along the course, pxPerMeter screen pixels to a meter.
    draw(ctx, name, x, y, pxPerMeter, courseDegrees, opts) {
      const m = BY_NAME.get(name);
      if (!m) return false;
      const o = opts || {};
      const heading = toRadians(courseDegrees || 0);
      const tint = o.tint || DEFAULT_TINT;
      ctx.save();
      if (!o.outline && !o.flat) drawShadow(ctx, m, x, y, pxPerMeter, heading);
      ctx.translate(x, y);
      ctx.rotate(heading);
      ctx.scale(pxPerMeter, pxPerMeter);
      if (o.outline) drawOutline(ctx, m, pxPerMeter, o);
      else DRAWERS[m.kind].draw(ctx, m, (hex) => tinted(hex, tint));
      ctx.restore();
      return true;
    },
    // Returns the half size in screen pixels a model covers at this scale, for labels and taps.
    reachPx(name, pxPerMeter) {
      const m = BY_NAME.get(name);
      return m ? reachMeters(m) * pxPerMeter : 0;
    },
    // Draws a model fitted into a square of this many pixels, nose up, for the point dropper.
    swatch(ctx, name, sizePx) {
      const m = BY_NAME.get(name);
      if (!m) return;
      const fit = (sizePx * SWATCH_FILL) / (reachMeters(m) * 2);
      this.draw(ctx, name, sizePx / 2, sizePx / 2, fit, 0, { flat: true });
      ctx.save();
      ctx.globalCompositeOperation = "destination-over";
      ctx.translate(sizePx / 2, sizePx / 2);
      ctx.scale(fit, fit);
      drawOutline(ctx, m, fit, { stroke: SWATCH_RIM_COLOR, weight: SWATCH_RIM_PX });
      ctx.restore();
    },
  };

  window.Vehicles = Vehicles;
})();
