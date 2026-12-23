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

  // How a fuselage curves, as fractions of its half width, nose length and tail length.
  const FUSELAGE_CURVE = { pointedNose: 0.15, roundNose: 0.6, shoulder: 0.4, tail: 0.3 };

  function roundRect(path, x, y, w, h, r) {
    path.roundRect(x, y, w, h, Math.min(r, w / 2, h / 2));
    return path;
  }

  // A fuselage that rounds at the nose and narrows to the tail, from noseY to tailY.
  function fuselagePath(halfWidth, noseY, tailY, noseLength, tailLength, tailHalfWidth, pointed) {
    const p = new Path2D();
    const shoulder = noseY + noseLength;
    const taper = tailY - tailLength;
    const tipHalfWidth = halfWidth * (pointed ? FUSELAGE_CURVE.pointedNose : FUSELAGE_CURVE.roundNose);
    const shoulderBend = shoulder - noseLength * FUSELAGE_CURVE.shoulder;
    const tailBend = tailY - tailLength * FUSELAGE_CURVE.tail;
    p.moveTo(0, noseY);
    p.bezierCurveTo(tipHalfWidth, noseY, halfWidth, shoulderBend, halfWidth, shoulder);
    p.lineTo(halfWidth, taper);
    p.quadraticCurveTo(halfWidth, tailBend, tailHalfWidth, tailY);
    p.lineTo(-tailHalfWidth, tailY);
    p.quadraticCurveTo(-halfWidth, tailBend, -halfWidth, taper);
    p.lineTo(-halfWidth, shoulder);
    p.bezierCurveTo(-halfWidth, shoulderBend, -tipHalfWidth, noseY, 0, noseY);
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

  // Where the light and the plain color fall across a rounded part, and how dark its lit edge is next to its far edge.
  const ROUNDED_SHADE = { litEdge: 0.6, highlightAt: 0.32, colorAt: 0.62 };
  // Where the plain color falls between a wing's leading and trailing edges.
  const WING_COLOR_AT = 0.35;
  const GLASS_STREAK = { at: 0.32, lighten: 0.42 };

  // Shades a part like a rounded surface lit from the left, across its width.
  function acrossGradient(ctx, halfWidth, color, x = 0) {
    const g = ctx.createLinearGradient(x - halfWidth, 0, x + halfWidth, 0);
    g.addColorStop(0, lighten(color, -SHADE.edge * ROUNDED_SHADE.litEdge));
    g.addColorStop(ROUNDED_SHADE.highlightAt, lighten(color, SHADE.highlight));
    g.addColorStop(ROUNDED_SHADE.colorAt, color);
    g.addColorStop(1, lighten(color, -SHADE.edge));
    return g;
  }

  // Shades a wing like an airfoil, lighter at the leading edge and darker at the trailing edge.
  function chordGradient(ctx, leading, trailing, color) {
    const g = ctx.createLinearGradient(0, leading, 0, trailing);
    g.addColorStop(0, lighten(color, SHADE.leadingEdge));
    g.addColorStop(WING_COLOR_AT, color);
    g.addColorStop(1, lighten(color, -SHADE.trailingEdge));
    return g;
  }

  // Shades glass dark with a light streak, as a windshield catches the sky.
  function glassGradient(ctx, halfWidth, paint) {
    const g = ctx.createLinearGradient(-halfWidth, 0, halfWidth, 0);
    g.addColorStop(0, paint(PAINT.glass));
    g.addColorStop(GLASS_STREAK.at, paint(lighten(PAINT.glass, GLASS_STREAK.lighten)));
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

  // An aircraft's outline is this fraction of its length wide, but never thinner than the minimum.
  const OUTLINE_PER_LENGTH = 0.004;
  const MIN_PLANE_OUTLINE_METERS = 0.04;
  const MIN_HELI_OUTLINE_METERS = 0.03;

  // How wide the tail end, wing roots, tail roots and booms are, as fractions of the fuselage's half width.
  const PLANE_BODY = { tailEnd: 0.18, podTailEnd: 0.5, wingRoot: 0.9, tailRoot: 0.5, boomHalfWidth: 0.35 };

  // A propeller nacelle's length is a fraction of the aircraft's and the rest are fractions of the nacelle's.
  const PROP_NACELLE = {
    length: 0.15,
    minLengthMeters: 1,
    halfWidth: 0.13,
    minHalfWidthMeters: 0.35,
    aheadOfWing: 0.4,
    propAheadOfWing: 0.42,
  };
  // The propeller's diameter as a fraction of the wingspan, and its blades' depth as a fraction of its radius.
  const PROPELLER = { diameter: 0.1, minDiameterMeters: 1.6, depth: 0.06, minDepthMeters: 0.12 };
  // A jet engine's length is a fraction of the aircraft's and its half width is a fraction of its own length.
  const JET_ENGINE = { length: 0.1, minLengthMeters: 1.2, maxLengthMeters: 6.5, halfWidth: 0.2 };
  // How far a wing engine sits ahead of the wing in engine lengths, and its corners in half widths.
  const WING_JET = { aheadOfWing: 0.55, corner: 0.8 };
  // Two engines on one pylon sit this fraction of the pitch to each side, with the pitch in engine half widths.
  const PAIRED_JETS = { offset: 0.7, pitch: 2.2 };
  // Engines on the rear fuselage as fractions of a wing engine's half width and length.
  const REAR_JET = { halfWidth: 1.1, length: 0.9 };
  // Half the propeller's diameter as a fraction of the wingspan.
  const NOSE_PROPELLER = { radius: 0.07, aheadOfNoseMeters: 0.15, depthMeters: 0.16 };
  const PUSHER_PROPELLER = { radius: 0.06, aheadOfTailMeters: 0.05, depthMeters: 0.12 };
  // Half the width the light falls across on engine nacelles, as a fraction of the aircraft's length.
  const NACELLE_SHADE_HALF_WIDTH = 0.03;

  // The stripe along the fuselage, its half width in body half widths and the rest in aircraft lengths.
  const PLANE_STRIPE = { halfWidth: 0.12, at: 0.15, length: 0.62 };
  // The hump's widths are fractions of the body's half width and the rest are fractions of the aircraft's length.
  const HUMP = { halfWidth: 0.62, tailEnd: 0.3, start: 0.02, noseLength: 0.08, tailLength: 0.06 };

  // Where twin fins stand, as fractions of the tail's half span or the body's half width.
  const TWIN_FINS = { onTail: 0.96, onBody: 0.75 };
  // A fin's length and lead are fractions of the tail's root, and its width is a fraction of the body's half width.
  const FIN = { length: 1.3, aheadOfTail: 0.35, width: 0.22, minWidthMeters: 0.12, outline: 0.7 };

  // A fighter's bubble canopy, its half width in body half widths and the rest in aircraft lengths.
  const FIGHTER_CANOPY = { length: 0.13, minLengthMeters: 0.8, at: 0.2, halfWidth: 0.55 };
  // An airliner's windshield starts at a fraction of the nose and curves back in steps of the aircraft's length.
  const WINDSHIELD = {
    at: 0.55,
    step: 0.012,
    frontHalfWidth: 0.7,
    backHalfWidth: 0.55,
    backCornerSteps: 2.5,
    backMiddleSteps: 1.5,
  };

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
    const tailHalfWidth = L.bodyHalf * (m.booms ? PLANE_BODY.podTailEnd : PLANE_BODY.tailEnd);
    const body = fuselagePath(
      L.bodyHalf,
      L.nose,
      L.tailY,
      m.length * m.nose,
      m.length * m.tailCone,
      tailHalfWidth,
      pointed,
    );
    const wingRootX = L.bodyHalf * PLANE_BODY.wingRoot;
    const wings = panelPair(wingRootX, L.wing.leading, L.wing.root, L.half, L.wing.tipLeading, L.wing.tip);
    const tailRootX = L.bodyHalf * PLANE_BODY.tailRoot;
    const tail = panelPair(tailRootX, L.tail.leading, L.tail.root, L.tail.half, L.tail.tipLeading, L.tail.tip);
    const booms = new Path2D();
    if (m.booms) {
      const boomHalf = L.bodyHalf * PLANE_BODY.boomHalfWidth;
      for (const side of [1, -1]) {
        roundRect(booms, side * m.booms - boomHalf, L.wing.leading, boomHalf * 2, L.tailY - L.wing.leading, boomHalf);
      }
    }
    return { L, body, wings, tail, booms };
  }

  // Adds one propeller nacelle and its blade disc, seen edge on, at a point along the wing.
  function addPropEngine(nacelles, props, m, x, leading) {
    const length = Math.max(PROP_NACELLE.minLengthMeters, m.length * PROP_NACELLE.length);
    const halfWidth = Math.max(PROP_NACELLE.minHalfWidthMeters, length * PROP_NACELLE.halfWidth);
    const front = leading - length * PROP_NACELLE.aheadOfWing;
    roundRect(nacelles, x - halfWidth, front, halfWidth * 2, length, halfWidth);
    const radius = Math.max(PROPELLER.minDiameterMeters, m.span * PROPELLER.diameter) / 2;
    const depth = Math.max(PROPELLER.minDepthMeters, radius * PROPELLER.depth);
    props.rect(x - radius, leading - length * PROP_NACELLE.propAheadOfWing, radius * 2, depth);
  }

  // The engines hung under the wings or on the rear fuselage, and the propellers.
  function engineParts(m, L) {
    const nacelles = new Path2D();
    const props = new Path2D();
    const jetLength = Math.min(
      JET_ENGINE.maxLengthMeters,
      Math.max(JET_ENGINE.minLengthMeters, m.length * JET_ENGINE.length),
    );
    const jetHalf = jetLength * JET_ENGINE.halfWidth;
    for (const e of m.engines || []) {
      const x = L.half * e.at;
      const leading = wingLeadingAt(L, x);
      for (const side of [1, -1]) {
        if (e.kind === "prop") {
          addPropEngine(nacelles, props, m, side * x, leading);
          continue;
        }
        const offsets = e.kind === "pair" ? [-PAIRED_JETS.offset, PAIRED_JETS.offset] : [0];
        const front = leading - jetLength * WING_JET.aheadOfWing;
        for (const o of offsets) {
          const cx = side * x + o * jetHalf * PAIRED_JETS.pitch;
          roundRect(nacelles, cx - jetHalf, front, jetHalf * 2, jetLength, jetHalf * WING_JET.corner);
        }
      }
    }
    if (m.rearEngines) {
      const r = m.rearEngines;
      const y = L.nose + m.length * r.at;
      const rearHalf = jetHalf * REAR_JET.halfWidth;
      const xs = r.count === 3 ? [-r.offset, 0, r.offset] : [-r.offset, r.offset];
      for (const x of xs) roundRect(nacelles, x - rearHalf, y, rearHalf * 2, jetLength * REAR_JET.length, jetHalf);
    }
    if (m.tailEngine) roundRect(nacelles, -jetHalf, L.tail.leading - jetLength / 2, jetHalf * 2, jetLength, jetHalf);
    if (m.nosePropeller) {
      const radius = m.span * NOSE_PROPELLER.radius;
      props.rect(-radius, L.nose - NOSE_PROPELLER.aheadOfNoseMeters, radius * 2, NOSE_PROPELLER.depthMeters);
    }
    if (m.pusher) {
      const radius = m.span * PUSHER_PROPELLER.radius;
      props.rect(-radius, L.tailY - PUSHER_PROPELLER.aheadOfTailMeters, radius * 2, PUSHER_PROPELLER.depthMeters);
    }
    return { nacelles, props };
  }

  function drawPlane(ctx, m, paint) {
    const { L, body, wings, tail, booms } = planeParts(m);
    const { nacelles, props } = engineParts(m, L);
    const bodyColor = paint(m.colors.body);
    const wingColor = paint(m.colors.wing || lighten(m.colors.body, -SHADE.panel / 2));
    const lineWidth = Math.max(MIN_PLANE_OUTLINE_METERS, m.length * OUTLINE_PER_LENGTH);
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
    const nacelleShadeHalf = m.length * NACELLE_SHADE_HALF_WIDTH;
    fill(ctx, nacelles, acrossGradient(ctx, nacelleShadeHalf, lighten(bodyColor, -SHADE.panel)));
    edge(ctx, nacelles, outlineColor, lineWidth);
    if (m.booms) {
      fill(ctx, booms, wingColor);
      edge(ctx, booms, outlineColor, lineWidth);
    }
    fill(ctx, body, acrossGradient(ctx, L.bodyHalf, bodyColor));
    edge(ctx, body, outlineColor, lineWidth);
    if (m.hump) drawHump(ctx, m, L, bodyColor);
    if (m.colors.stripe) {
      const stripeHalf = L.bodyHalf * PLANE_STRIPE.halfWidth;
      ctx.fillStyle = paint(m.colors.stripe);
      ctx.fillRect(-stripeHalf, L.nose + m.length * PLANE_STRIPE.at, stripeHalf * 2, m.length * PLANE_STRIPE.length);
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
    const half = L.bodyHalf * HUMP.halfWidth;
    const end = L.nose + m.length * m.hump;
    const hump = fuselagePath(
      half,
      L.nose + m.length * HUMP.start,
      end,
      m.length * HUMP.noseLength,
      m.length * HUMP.tailLength,
      L.bodyHalf * HUMP.tailEnd,
      false,
    );
    fill(ctx, hump, acrossGradient(ctx, half, lighten(bodyColor, SHADE.panel / 2)));
  }

  // The vertical fins, which look like thin raised strips from above.
  function finPositions(m, L) {
    if (m.fins === 2 && m.finsAtTips) return [L.tail.half * TWIN_FINS.onTail, -L.tail.half * TWIN_FINS.onTail];
    if (m.fins === 2) return [L.bodyHalf * TWIN_FINS.onBody, -L.bodyHalf * TWIN_FINS.onBody];
    if (m.booms) return [m.booms, -m.booms];
    return [0];
  }

  function drawFins(ctx, m, L, paint, outlineColor, lineWidth) {
    const finColor = paint(m.colors.accent || lighten(m.colors.body, -SHADE.panel));
    const finLength = L.tail.root * FIN.length;
    const finWidth = Math.max(FIN.minWidthMeters, L.bodyHalf * FIN.width);
    const finFront = L.tail.leading - finLength * FIN.aheadOfTail;
    for (const x of finPositions(m, L)) {
      const fin = roundRect(new Path2D(), x - finWidth / 2, finFront, finWidth, finLength, finWidth / 2);
      fill(ctx, fin, acrossGradient(ctx, finWidth, finColor, x));
      edge(ctx, fin, outlineColor, lineWidth * FIN.outline);
    }
  }

  function drawCanopy(ctx, m, L, paint) {
    if (m.canopy === "none") return;
    ctx.fillStyle = glassGradient(ctx, L.bodyHalf, paint);
    if (m.canopy === "fighter") {
      const length = Math.max(FIGHTER_CANOPY.minLengthMeters, m.length * FIGHTER_CANOPY.length);
      const middle = L.nose + m.length * FIGHTER_CANOPY.at;
      ctx.fill(ellipsePath(0, middle, L.bodyHalf * FIGHTER_CANOPY.halfWidth, length / 2));
      return;
    }
    const y = L.nose + m.length * m.nose * WINDSHIELD.at;
    const step = m.length * WINDSHIELD.step;
    const frontHalf = L.bodyHalf * WINDSHIELD.frontHalfWidth;
    const backHalf = L.bodyHalf * WINDSHIELD.backHalfWidth;
    const backCornerY = y + step * WINDSHIELD.backCornerSteps;
    const windshield = new Path2D();
    windshield.moveTo(-frontHalf, y + step);
    windshield.quadraticCurveTo(0, y - step, frontHalf, y + step);
    windshield.lineTo(backHalf, backCornerY);
    windshield.quadraticCurveTo(0, y + step * WINDSHIELD.backMiddleSteps, -backHalf, backCornerY);
    windshield.closePath();
    ctx.fill(windshield);
  }

  function planeSilhouette(m) {
    const { body, wings, tail, booms, L } = planeParts(m);
    const p = new Path2D();
    for (const part of [wings, tail, body, booms, engineParts(m, L).nacelles]) p.addPath(part);
    return p;
  }

  // The corners down one side of the F-117, as fractions of its half span and of its length from the nose.
  const STEALTH_CORNERS = [
    [1, 0.72],
    [0.72, 0.8],
    [0.42, 0.74],
    [0.5, 1],
    [0.2, 0.86],
  ];
  const STEALTH_SHADE = { body: 0.12, ridge: 0.3, outline: 0.5, glass: 0.25 };
  // The lines on the F-117 as fractions of its length, with the ridge ending behind its center.
  const STEALTH_LINES = { ridgeWidth: 0.004, ridgeEnd: 0.36, outlineWidth: 0.005 };
  // The canopy sits ahead of the center, its half width in spans and the rest in lengths.
  const STEALTH_CANOPY = { aheadOfCenter: 0.3, halfWidth: 0.04, halfLength: 0.06 };

  // The F-117's faceted arrowhead seen from above.
  function stealthPath(m) {
    const n = -m.length / 2;
    const half = m.span / 2;
    const p = new Path2D();
    p.moveTo(0, n);
    for (const [x, y] of STEALTH_CORNERS) p.lineTo(half * x, n + m.length * y);
    for (const [x, y] of STEALTH_CORNERS.slice().reverse()) p.lineTo(-half * x, n + m.length * y);
    p.closePath();
    return p;
  }

  function drawStealth(ctx, m, paint) {
    const shape = stealthPath(m);
    const color = paint(m.colors.body);
    fill(ctx, shape, acrossGradient(ctx, m.span / 2, lighten(color, STEALTH_SHADE.body)));
    ctx.strokeStyle = lighten(color, STEALTH_SHADE.ridge);
    ctx.lineWidth = m.length * STEALTH_LINES.ridgeWidth;
    ctx.beginPath();
    ctx.moveTo(0, -m.length / 2);
    ctx.lineTo(0, m.length * STEALTH_LINES.ridgeEnd);
    ctx.stroke();
    edge(ctx, shape, lighten(color, -STEALTH_SHADE.outline), m.length * STEALTH_LINES.outlineWidth);
    const { aheadOfCenter, halfWidth, halfLength } = STEALTH_CANOPY;
    ctx.fillStyle = paint(lighten(PAINT.glass, STEALTH_SHADE.glass));
    ctx.fill(ellipsePath(0, -m.length * aheadOfCenter, m.span * halfWidth, m.length * halfLength));
  }

  // ---- Helicopters ----

  // The nose and tail are fractions of the body's length and the other values are fractions of its half width.
  const HELI_BODY = { noseLength: 0.28, tailLength: 0.3, tailEnd: 0.4, tandemCorner: 0.9 };
  // The tail boom's half width in body half widths, how much wider its root is, and where it starts in body lengths.
  const HELI_BOOM = {
    halfWidth: 0.18,
    minHalfWidthMeters: 0.12,
    rootWidening: 1.6,
    startsAt: 0.85,
    shadeHalfWidth: 0.3,
  };
  // The tail plane's half width in body half widths, and its place and depth in helicopter lengths.
  const HELI_TAIL_PLANE = { halfWidth: 0.9, aheadOfTail: 0.1, chord: 0.04, cornerMeters: 0.1 };
  // The weapon stubs start at a fraction of the body's length, with their depth in helicopter lengths.
  const HELI_STUBS = { at: 0.45, chord: 0.07, cornerMeters: 0.15 };
  // The colored band's half width in body half widths, its place in body lengths and its depth in helicopter lengths.
  const HELI_BAND = { halfWidth: 0.9, at: 0.62, depth: 0.03 };
  // The cockpit glass, its half width in body half widths and the rest in helicopter lengths.
  const HELI_COCKPIT = { at: 0.07, halfWidth: 0.78, halfLength: 0.06 };
  // A single rotor's hub in body lengths from the nose, and tandem hubs in helicopter lengths from each end.
  const ROTOR_HUB = { single: 0.42, tandemFront: 0.12, tandemRear: 0.1 };
  // A blade's width is a fraction of the rotor's radius, and its edge and hub are fractions of that width.
  const ROTOR_BLADE = { width: 0.07, minWidthMeters: 0.18, edge: 0.2, hubRadius: 1.4 };
  // The tail rotor's radius in rotor spans, its offset in body half widths and the rest in helicopter lengths.
  const TAIL_ROTOR = {
    radius: 0.1,
    minRadiusMeters: 0.5,
    width: 0.012,
    minWidthMeters: 0.1,
    aheadOfTail: 0.02,
    besideBoom: 0.2,
  };

  function heliParts(m) {
    const nose = -m.length / 2;
    const bodyLength = m.length * (1 - m.boom);
    const bodyHalf = (m.length * m.body) / 2;
    const body = m.tandem
      ? roundRect(new Path2D(), -bodyHalf, nose, bodyHalf * 2, m.length, bodyHalf * HELI_BODY.tandemCorner)
      : fuselagePath(
          bodyHalf,
          nose,
          nose + bodyLength,
          bodyLength * HELI_BODY.noseLength,
          bodyLength * HELI_BODY.tailLength,
          bodyHalf * HELI_BODY.tailEnd,
          false,
        );
    const boom = new Path2D();
    if (!m.tandem) {
      const boomHalf = Math.max(HELI_BOOM.minHalfWidthMeters, bodyHalf * HELI_BOOM.halfWidth);
      const rootHalf = boomHalf * HELI_BOOM.rootWidening;
      const boomFront = nose + bodyLength * HELI_BOOM.startsAt;
      boom.moveTo(-rootHalf, boomFront);
      boom.lineTo(rootHalf, boomFront);
      boom.lineTo(boomHalf, m.length / 2);
      boom.lineTo(-boomHalf, m.length / 2);
      boom.closePath();
      const planeHalf = bodyHalf * HELI_TAIL_PLANE.halfWidth;
      const planeFront = m.length / 2 - m.length * HELI_TAIL_PLANE.aheadOfTail;
      const planeChord = m.length * HELI_TAIL_PLANE.chord;
      roundRect(boom, -planeHalf, planeFront, planeHalf * 2, planeChord, HELI_TAIL_PLANE.cornerMeters);
    }
    const stubs = new Path2D();
    if (m.stubs) {
      const stubsFront = nose + bodyLength * HELI_STUBS.at;
      roundRect(stubs, -m.stubs / 2, stubsFront, m.stubs, m.length * HELI_STUBS.chord, HELI_STUBS.cornerMeters);
    }
    return { nose, body, boom, stubs, bodyHalf, bodyLength };
  }

  // The hubs the main rotors turn around, one for most helicopters and two for tandem ones.
  function rotorHubs(m, parts) {
    if (!m.tandem) return [parts.nose + parts.bodyLength * ROTOR_HUB.single];
    return [parts.nose + m.length * ROTOR_HUB.tandemFront, m.length / 2 - m.length * ROTOR_HUB.tandemRear];
  }

  function bladeWidthOf(radius) {
    return Math.max(ROTOR_BLADE.minWidthMeters, radius * ROTOR_BLADE.width);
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
    edge(ctx, path, paint(lighten(PAINT.black, SHADE.highlight)), bladeWidth * ROTOR_BLADE.edge);
    const hubRadius = bladeWidth * ROTOR_BLADE.hubRadius;
    ctx.fillStyle = paint(PAINT.darkGray);
    ctx.fill(ellipsePath(cx, cy, hubRadius, hubRadius));
  }

  function drawTailRotor(ctx, m, bodyHalf, paint) {
    const radius = Math.max(TAIL_ROTOR.minRadiusMeters, m.span * TAIL_ROTOR.radius);
    const width = Math.max(TAIL_ROTOR.minWidthMeters, m.length * TAIL_ROTOR.width);
    const front = m.length / 2 - radius - m.length * TAIL_ROTOR.aheadOfTail;
    ctx.fillStyle = paint(PAINT.black);
    ctx.fillRect(bodyHalf * TAIL_ROTOR.besideBoom, front, width, radius * 2);
  }

  function drawHeli(ctx, m, paint) {
    const parts = heliParts(m);
    const color = paint(m.colors.body);
    const outlineColor = lighten(color, -SHADE.outline);
    const lineWidth = Math.max(MIN_HELI_OUTLINE_METERS, m.length * OUTLINE_PER_LENGTH);
    fill(ctx, parts.stubs, paint(lighten(m.colors.body, -SHADE.panel)));
    fill(ctx, parts.boom, acrossGradient(ctx, parts.bodyHalf * HELI_BOOM.shadeHalfWidth, color));
    edge(ctx, parts.boom, outlineColor, lineWidth);
    fill(ctx, parts.body, acrossGradient(ctx, parts.bodyHalf, color));
    edge(ctx, parts.body, outlineColor, lineWidth);
    if (m.colors.accent) {
      const bandHalf = parts.bodyHalf * HELI_BAND.halfWidth;
      const bandFront = parts.nose + parts.bodyLength * HELI_BAND.at;
      ctx.fillStyle = paint(m.colors.accent);
      ctx.fillRect(-bandHalf, bandFront, bandHalf * 2, m.length * HELI_BAND.depth);
    }
    const glassMiddle = parts.nose + m.length * HELI_COCKPIT.at;
    const glassHalf = parts.bodyHalf * HELI_COCKPIT.halfWidth;
    ctx.fillStyle = glassGradient(ctx, parts.bodyHalf, paint);
    ctx.fill(ellipsePath(0, glassMiddle, glassHalf, m.length * HELI_COCKPIT.halfLength));
    const radius = m.span / 2;
    rotorHubs(m, parts).forEach((y, i) => drawRotor(ctx, 0, y, radius, m.blades, paint, rotorPhase(m, i)));
    if (!m.tandem) drawTailRotor(ctx, m, parts.bodyHalf, paint);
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

  // The fuselage as fractions of the length, except the tail end in body half widths.
  const TILTROTOR_BODY = { halfWidth: 0.075, noseLength: 0.14, tailLength: 0.3, tailEnd: 0.3 };
  // The wing and tail as fractions of the length from the center.
  const TILTROTOR_WING = { aheadOfCenter: 0.08, chord: 0.13, cornerMeters: 0.3 };
  const TILTROTOR_TAIL = { halfSpan: 0.17, leading: 0.36, chord: 0.07, cornerMeters: 0.2 };
  const TILTROTOR_NACELLE_METERS = { halfWidth: 0.55, aheadOfWing: 1.6, length: 4.4, corner: 0.5, shadeHalfWidth: 0.6 };
  // The cockpit glass, its half width in body half widths and the rest in lengths.
  const TILTROTOR_COCKPIT = { aheadOfCenter: 0.4, halfWidth: 0.7, halfLength: 0.05 };
  const TILTROTOR_ROTOR = { aheadOfWingMeters: 1.4, blades: 3, phaseDegrees: 30 };
  const TILTROTOR_OUTLINE_METERS = 0.06;

  function tiltrotorParts(m) {
    const bodyHalf = m.length * TILTROTOR_BODY.halfWidth;
    const body = fuselagePath(
      bodyHalf,
      -m.length / 2,
      m.length / 2,
      m.length * TILTROTOR_BODY.noseLength,
      m.length * TILTROTOR_BODY.tailLength,
      bodyHalf * TILTROTOR_BODY.tailEnd,
      false,
    );
    const wingY = -m.length * TILTROTOR_WING.aheadOfCenter;
    const wingHalf = (m.span - m.rotor) / 2;
    const wingChord = m.length * TILTROTOR_WING.chord;
    const wing = roundRect(new Path2D(), -wingHalf, wingY, wingHalf * 2, wingChord, TILTROTOR_WING.cornerMeters);
    const tailHalf = m.length * TILTROTOR_TAIL.halfSpan;
    const tail = roundRect(
      new Path2D(),
      -tailHalf,
      m.length * TILTROTOR_TAIL.leading,
      tailHalf * 2,
      m.length * TILTROTOR_TAIL.chord,
      TILTROTOR_TAIL.cornerMeters,
    );
    const nacelles = new Path2D();
    const { halfWidth, aheadOfWing, length, corner } = TILTROTOR_NACELLE_METERS;
    for (const side of [1, -1]) {
      roundRect(nacelles, side * wingHalf - halfWidth, wingY - aheadOfWing, halfWidth * 2, length, corner);
    }
    return { body, wing, tail, nacelles, wingHalf, wingY, wingChord, bodyHalf };
  }

  function drawTiltrotor(ctx, m, paint) {
    const t = tiltrotorParts(m);
    const color = paint(m.colors.body);
    const outlineColor = lighten(color, -SHADE.outline);
    const { leading, chord } = TILTROTOR_TAIL;
    fill(ctx, t.tail, chordGradient(ctx, m.length * leading, m.length * (leading + chord), color));
    fill(ctx, t.body, acrossGradient(ctx, t.bodyHalf, color));
    edge(ctx, t.body, outlineColor, TILTROTOR_OUTLINE_METERS);
    fill(ctx, t.wing, chordGradient(ctx, t.wingY, t.wingY + t.wingChord, color));
    edge(ctx, t.wing, outlineColor, TILTROTOR_OUTLINE_METERS);
    const nacelleColor = lighten(color, -SHADE.panel);
    fill(ctx, t.nacelles, acrossGradient(ctx, TILTROTOR_NACELLE_METERS.shadeHalfWidth, nacelleColor));
    const glassHalf = t.bodyHalf * TILTROTOR_COCKPIT.halfWidth;
    const glassMiddle = -m.length * TILTROTOR_COCKPIT.aheadOfCenter;
    ctx.fillStyle = glassGradient(ctx, t.bodyHalf, paint);
    ctx.fill(ellipsePath(0, glassMiddle, glassHalf, m.length * TILTROTOR_COCKPIT.halfLength));
    const { aheadOfWingMeters, blades, phaseDegrees } = TILTROTOR_ROTOR;
    const rotorY = t.wingY - aheadOfWingMeters;
    for (const side of [1, -1]) {
      drawRotor(ctx, side * t.wingHalf, rotorY, m.rotor / 2, blades, paint, phaseDegrees);
    }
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
  const CAR_OUTLINE_METERS = 0.04;
  const TRUCK_OUTLINE_METERS = 0.05;
  const ARMOR_OUTLINE_METERS = 0.05;
  // How much darker than the body the details on top of a vehicle are.
  const DETAIL_SHADE = { hatch: 0.3, recess: 0.35, camo: 0.45, bed: 0.45, ring: 0.5 };

  // A tire's size as fractions of the vehicle's length and width, and its place and corners in tire widths.
  const TIRE = { length: 0.15, maxLengthMeters: 1.2, width: 0.16, maxWidthMeters: 0.5, insideBody: 0.35, corner: 0.3 };
  // A body's corner radius as a fraction of its width.
  const BODY_CORNER = { radius: 0.2, maxRadiusMeters: 0.5 };
  // How far the glass sits in from each side of a car as a fraction of its width.
  const CAR_GLASS = { inset: 0.12, cornerMeters: 0.2 };
  // The roof is narrower than the body by this many glass insets, and lighter by a fraction of a panel's shade.
  const CAR_ROOF = { insets: 2.4, cornerMeters: 0.18, shade: 0.4 };
  // The pickup's bed is narrower than the body by this many glass insets, with its place in lengths from the front.
  const PICKUP_BED = { insets: 1.4, at: 0.62, length: 0.34, cornerMeters: 0.1 };
  // The gunner's ring on a HMMWV's roof, its place in lengths and its radii in widths.
  const GUNNER_RING = { at: 0.55, radius: 0.22, hatchRadius: 0.12, lineWidthMeters: 0.12 };

  function axlesFor(style) {
    if (style === "bus") return AXLES.bus;
    if (style in CAB_LENGTH) return AXLES.truck;
    return AXLES.car;
  }

  function drawWheels(ctx, m, axles, paint) {
    const tireLength = Math.min(TIRE.maxLengthMeters, m.length * TIRE.length);
    const tireWidth = Math.min(TIRE.maxWidthMeters, m.span * TIRE.width);
    ctx.fillStyle = paint(PAINT.tire);
    for (const a of axles) {
      const y = -m.length / 2 + m.length * a;
      for (const side of [1, -1]) {
        const x = side * (m.span / 2 - tireWidth * TIRE.insideBody);
        ctx.beginPath();
        ctx.roundRect(x - tireWidth / 2, y - tireLength / 2, tireWidth, tireLength, tireWidth * TIRE.corner);
        ctx.fill();
      }
    }
  }

  function bodyPath(m) {
    const corner = Math.min(BODY_CORNER.maxRadiusMeters, m.span * BODY_CORNER.radius);
    return roundRect(new Path2D(), -m.span / 2, -m.length / 2, m.span, m.length, corner);
  }

  // A car body with its windshield, roof and rear window, lit from the left.
  function drawCarBody(ctx, m, paint) {
    const front = -m.length / 2;
    const r = CAR_ROOFS[m.style] || CAR_ROOFS.sedan;
    const half = m.span / 2;
    const color = paint(m.colors.body);
    const body = bodyPath(m);
    fill(ctx, body, acrossGradient(ctx, half, color));
    edge(ctx, body, lighten(color, -SHADE.outline), CAR_OUTLINE_METERS);
    const inset = m.span * CAR_GLASS.inset;
    const glass = roundRect(
      new Path2D(),
      -half + inset,
      front + m.length * r.windshield,
      m.span - inset * 2,
      m.length * (r.end - r.windshield),
      CAR_GLASS.cornerMeters,
    );
    fill(ctx, glass, glassGradient(ctx, half, paint));
    const roofColor = paint(m.colors.roof || lighten(m.colors.body, SHADE.panel * CAR_ROOF.shade));
    const roofWidth = m.span - inset * CAR_ROOF.insets;
    const roof = roundRect(
      new Path2D(),
      -roofWidth / 2,
      front + m.length * r.roof,
      roofWidth,
      m.length * (r.rear - r.roof),
      CAR_ROOF.cornerMeters,
    );
    fill(ctx, roof, acrossGradient(ctx, half - inset, roofColor));
    if (m.style === "pickup") drawPickupBed(ctx, m, inset, paint);
    if (m.style === "hmmwv") drawGunnerRing(ctx, m, paint);
    if (m.camo) drawCamo(ctx, m, paint);
  }

  function drawPickupBed(ctx, m, inset, paint) {
    const width = m.span - inset * PICKUP_BED.insets;
    const front = -m.length / 2 + m.length * PICKUP_BED.at;
    const length = m.length * PICKUP_BED.length;
    const bed = roundRect(new Path2D(), -width / 2, front, width, length, PICKUP_BED.cornerMeters);
    fill(ctx, bed, paint(lighten(m.colors.body, -DETAIL_SHADE.bed)));
  }

  function drawGunnerRing(ctx, m, paint) {
    const y = -m.length / 2 + m.length * GUNNER_RING.at;
    const radius = m.span * GUNNER_RING.radius;
    const hatchRadius = m.span * GUNNER_RING.hatchRadius;
    const ringColor = paint(lighten(m.colors.body, -DETAIL_SHADE.ring));
    edge(ctx, ellipsePath(0, y, radius, radius), ringColor, GUNNER_RING.lineWidthMeters);
    ctx.fillStyle = paint(lighten(m.colors.body, -DETAIL_SHADE.hatch));
    ctx.fill(ellipsePath(0, y, hatchRadius, hatchRadius));
  }

  // Fixed darker patches for a camouflaged body, as fractions of its width and length.
  const CAMO_PATCHES = [
    [-0.25, -0.3, 0.2, 0.08],
    [0.2, -0.05, 0.18, 0.1],
    [-0.15, 0.22, 0.22, 0.07],
    [0.18, 0.36, 0.14, 0.06],
  ];

  function drawCamo(ctx, m, paint) {
    ctx.fillStyle = paint(lighten(m.colors.body, -DETAIL_SHADE.camo));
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

  // The box behind a truck's cab, its half width as a fraction of the truck's and a gap at each end.
  const TRUCK_BACK = { halfWidth: 0.94, gapMeters: 0.15, cornerMeters: 0.15, outlineMeters: 0.04 };
  // A plain box is lighter than the cab by this fraction of a panel's shade.
  const TRUCK_BOX_SHADE = 0.6;
  // The ribs that hold up a cargo bed's cover, measured from the cab and from the tail.
  const CARGO_RIB_METERS = { width: 0.07, afterCab: 0.8, beforeTail: 0.3 };
  // The stripe across the box in truck lengths, measured from the cab.
  const TRUCK_STRIPE = { afterCab: 0.3, depth: 0.05 };
  // The cab's windshield, its half width in truck half widths and the rest in truck lengths.
  const CAB_GLASS = { halfWidth: 0.82, at: 0.02, length: 0.05, minLengthMeters: 0.35, cornerMeters: 0.12 };
  // The hatches along a bus roof, their half width in bus half widths and the rest in bus lengths.
  const BUS_HATCHES = { first: 0.15, beforeTail: 0.1, spacing: 0.25, halfWidth: 0.45, length: 0.09 };
  // How far each ladder rail sits from the middle, as a fraction of the truck's width.
  const LADDER_RAIL_OFFSET = 0.16;
  const LADDER_METERS = { railHalfWidth: 0.08, firstRung: 0.3, rungDepth: 0.07 };
  // The light bar's half width in vehicle widths, and its place in lengths from the front.
  const LIGHT_BAR = { halfWidth: 0.32, depthMeters: 0.22, onTruckAt: 0.1, onCarAt: 0.45 };

  function truckBackShade(style) {
    if (style === "tanker") return SHADE.panel;
    if (style === "cargo") return -SHADE.panel;
    return SHADE.panel * TRUCK_BOX_SHADE;
  }

  // The part of a truck behind its cab: a tank, a covered cargo bed or a closed box.
  function drawTruckBack(ctx, m, from, paint, outlineColor) {
    const half = (m.span / 2) * TRUCK_BACK.halfWidth;
    const { gapMeters, cornerMeters } = TRUCK_BACK;
    const length = m.length / 2 - from - gapMeters * 2;
    const back = roundRect(new Path2D(), -half, from + gapMeters, half * 2, length, cornerMeters);
    fill(ctx, back, acrossGradient(ctx, half, paint(lighten(m.colors.body, truckBackShade(m.style)))));
    edge(ctx, back, outlineColor, TRUCK_BACK.outlineMeters);
    if (m.style === "cargo") {
      ctx.strokeStyle = paint(lighten(m.colors.body, -DETAIL_SHADE.recess));
      ctx.lineWidth = CARGO_RIB_METERS.width;
      const lastRibY = m.length / 2 - CARGO_RIB_METERS.beforeTail;
      crossLines(ctx, from + CARGO_RIB_METERS.afterCab, lastRibY, RIB_SPACING_METERS, half);
    }
    if (m.style === "ladder") drawLadder(ctx, m, from, paint);
    if (m.colors.stripe) {
      ctx.fillStyle = paint(m.colors.stripe);
      ctx.fillRect(-half, from + m.length * TRUCK_STRIPE.afterCab, half * 2, m.length * TRUCK_STRIPE.depth);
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
    edge(ctx, body, outlineColor, TRUCK_OUTLINE_METERS);
    const glassHalf = half * CAB_GLASS.halfWidth;
    const glass = roundRect(
      new Path2D(),
      -glassHalf,
      front + m.length * CAB_GLASS.at,
      glassHalf * 2,
      Math.max(CAB_GLASS.minLengthMeters, m.length * CAB_GLASS.length),
      CAB_GLASS.cornerMeters,
    );
    fill(ctx, glass, glassGradient(ctx, half, paint));
    if (m.style === "bus") drawBusHatches(ctx, m, paint);
    else drawTruckBack(ctx, m, front + CAB_LENGTH[m.style] * m.length, paint, outlineColor);
  }

  function drawBusHatches(ctx, m, paint) {
    const half = (m.span / 2) * BUS_HATCHES.halfWidth;
    const lastY = m.length / 2 - m.length * BUS_HATCHES.beforeTail;
    ctx.fillStyle = paint(lighten(m.colors.body, -DETAIL_SHADE.hatch));
    for (let y = -m.length / 2 + m.length * BUS_HATCHES.first; y < lastY; y += m.length * BUS_HATCHES.spacing) {
      ctx.fillRect(-half, y, half * 2, m.length * BUS_HATCHES.length);
    }
  }

  function drawLadder(ctx, m, from, paint) {
    const railX = m.span * LADDER_RAIL_OFFSET;
    const { railHalfWidth, firstRung, rungDepth } = LADDER_METERS;
    ctx.fillStyle = paint(PAINT.silver);
    ctx.fillRect(-railX - railHalfWidth, from, railHalfWidth * 2, m.length / 2 - from);
    ctx.fillRect(railX - railHalfWidth, from, railHalfWidth * 2, m.length / 2 - from);
    for (let y = from + firstRung; y < m.length / 2; y += RUNG_SPACING_METERS) {
      ctx.fillRect(-railX, y, railX * 2, rungDepth);
    }
  }

  function drawLights(ctx, m, y, paint) {
    const half = m.span * LIGHT_BAR.halfWidth;
    ctx.fillStyle = paint(PAINT.lightRed);
    ctx.fillRect(-half, y, half, LIGHT_BAR.depthMeters);
    ctx.fillStyle = paint(PAINT.lightBlue);
    ctx.fillRect(0, y, half, LIGHT_BAR.depthMeters);
  }

  // A tank's hull is this fraction of its length, since the gun reaches past the front.
  const TANK_HULL_LENGTH = 0.81;
  // A track's width in vehicle widths, and how much of it the hull leaves uncovered.
  const TRACK = { width: 0.18, uncovered: 0.8, linkShade: 0.25 };
  const TRACK_METERS = { corner: 0.25, linkWidth: 0.05, firstLink: 0.2 };
  const HULL_METERS = { inset: 0.1, corner: 0.25 };
  const GUN_HALF_WIDTH_METERS = 0.09;
  // How far the gun reaches back from the front in a tank's shadow, as a fraction of its length.
  const GUN_SHADOW_LENGTH = 0.3;
  // The turret's center in hull lengths from the front, its widths in hull half widths and its corners from its center.
  const TURRET = {
    at: 0.45,
    halfWidth: 0.85,
    frontHalfWidth: 0.6,
    frontMeters: 1.2,
    cheekMeters: 0.2,
    rearMeters: 1.9,
  };
  const TURRET_HATCHES = [
    { across: 0.4, behindMeters: 0.6, radiusMeters: 0.32 },
    { across: -0.4, behindMeters: 0.8, radiusMeters: 0.28 },
  ];
  // The hatches on a troop carrier, across in hull half widths and along in hull lengths.
  const COMMANDER_HATCH = { across: -0.4, at: 0.25, radiusMeters: 0.3 };
  const CARGO_HATCH = { halfWidth: 0.6, at: 0.55, length: 0.25 };

  function drawTracks(ctx, m, hullFront, hullLength, trackWidth, paint) {
    const rear = hullFront + hullLength;
    const lefts = [m.span / 2 - trackWidth, -m.span / 2];
    ctx.fillStyle = paint(PAINT.tire);
    for (const x of lefts) {
      ctx.beginPath();
      ctx.roundRect(x, hullFront, trackWidth, hullLength, TRACK_METERS.corner);
      ctx.fill();
    }
    ctx.strokeStyle = paint(lighten(PAINT.tire, TRACK.linkShade));
    ctx.lineWidth = TRACK_METERS.linkWidth;
    for (const x of lefts) {
      for (let y = hullFront + TRACK_METERS.firstLink; y < rear; y += TRACK_LINK_METERS) {
        ctx.beginPath();
        ctx.moveTo(x, y);
        ctx.lineTo(x + trackWidth, y);
        ctx.stroke();
      }
    }
  }

  function turretPath(hullHalf, turretY) {
    const half = hullHalf * TURRET.halfWidth;
    const frontHalf = hullHalf * TURRET.frontHalfWidth;
    const front = turretY - TURRET.frontMeters;
    const cheek = turretY + TURRET.cheekMeters;
    const rear = turretY + TURRET.rearMeters;
    const p = new Path2D();
    p.lineTo(-frontHalf, front);
    p.lineTo(frontHalf, front);
    p.lineTo(half, cheek);
    p.lineTo(half, rear);
    p.lineTo(-half, rear);
    p.lineTo(-half, cheek);
    p.closePath();
    return p;
  }

  function drawTurret(ctx, m, hullHalf, turretY, paint, outlineColor) {
    const turret = turretPath(hullHalf, turretY);
    const gunLength = turretY - TURRET.frontMeters + m.length / 2;
    ctx.fillStyle = paint(lighten(m.colors.body, -SHADE.panel));
    ctx.fillRect(-GUN_HALF_WIDTH_METERS, -m.length / 2, GUN_HALF_WIDTH_METERS * 2, gunLength);
    const turretColor = paint(lighten(m.colors.body, SHADE.panel / 2));
    fill(ctx, turret, acrossGradient(ctx, hullHalf * TURRET.halfWidth, turretColor));
    edge(ctx, turret, outlineColor, ARMOR_OUTLINE_METERS);
    ctx.fillStyle = paint(lighten(m.colors.body, -DETAIL_SHADE.recess));
    for (const { across, behindMeters, radiusMeters } of TURRET_HATCHES) {
      ctx.fill(ellipsePath(hullHalf * across, turretY + behindMeters, radiusMeters, radiusMeters));
    }
  }

  // A tracked vehicle: two tracks, a hull and, for a tank, a turret with its gun past the front.
  function drawTracked(ctx, m, paint) {
    const color = paint(m.colors.body);
    const outlineColor = lighten(color, -SHADE.outline);
    const hullLength = m.style === "tank" ? m.length * TANK_HULL_LENGTH : m.length;
    const hullFront = m.length / 2 - hullLength;
    const trackWidth = m.span * TRACK.width;
    drawTracks(ctx, m, hullFront, hullLength, trackWidth, paint);
    const hullHalf = m.span / 2 - trackWidth * TRACK.uncovered;
    const { inset, corner } = HULL_METERS;
    const hull = roundRect(new Path2D(), -hullHalf, hullFront + inset, hullHalf * 2, hullLength - inset * 2, corner);
    fill(ctx, hull, acrossGradient(ctx, hullHalf, color));
    edge(ctx, hull, outlineColor, ARMOR_OUTLINE_METERS);
    if (m.style === "tank") {
      drawTurret(ctx, m, hullHalf, hullFront + hullLength * TURRET.at, paint, outlineColor);
      return;
    }
    const { across, at, radiusMeters } = COMMANDER_HATCH;
    const cargoHalf = hullHalf * CARGO_HATCH.halfWidth;
    const cargoFront = hullFront + hullLength * CARGO_HATCH.at;
    ctx.fillStyle = paint(lighten(m.colors.body, -DETAIL_SHADE.hatch));
    ctx.fill(ellipsePath(hullHalf * across, hullFront + hullLength * at, radiusMeters, radiusMeters));
    ctx.fillRect(-cargoHalf, cargoFront, cargoHalf * 2, hullLength * CARGO_HATCH.length);
  }

  // The hull is narrower than the wheels by a fraction of the width on each side, and tapers ahead of its shoulders.
  const STRYKER_HULL = { sideInset: 0.06, noseHalfWidth: 0.7, shoulderAt: 0.18 };
  // The remote gun on the roof, its mount square and its barrel in lengths from the front.
  const STRYKER_GUN = {
    mountAt: 0.38,
    mountHalfWidthMeters: 0.45,
    barrelAt: 0.12,
    barrelLength: 0.27,
    barrelHalfWidthMeters: 0.05,
  };

  function drawStryker(ctx, m, paint) {
    drawWheels(ctx, m, AXLES.stryker, paint);
    const color = paint(m.colors.body);
    const half = m.span / 2 - m.span * STRYKER_HULL.sideInset;
    const front = -m.length / 2;
    const noseHalf = half * STRYKER_HULL.noseHalfWidth;
    const shoulder = front + m.length * STRYKER_HULL.shoulderAt;
    const hull = new Path2D();
    hull.moveTo(-noseHalf, front);
    hull.lineTo(noseHalf, front);
    hull.lineTo(half, shoulder);
    hull.lineTo(half, m.length / 2);
    hull.lineTo(-half, m.length / 2);
    hull.lineTo(-half, shoulder);
    hull.closePath();
    fill(ctx, hull, acrossGradient(ctx, half, color));
    edge(ctx, hull, lighten(color, -SHADE.outline), ARMOR_OUTLINE_METERS);
    const { mountAt, mountHalfWidthMeters, barrelAt, barrelLength, barrelHalfWidthMeters } = STRYKER_GUN;
    const mountSize = mountHalfWidthMeters * 2;
    ctx.fillStyle = paint(lighten(m.colors.body, -DETAIL_SHADE.hatch));
    ctx.fillRect(-mountHalfWidthMeters, front + m.length * mountAt, mountSize, mountSize);
    ctx.fillRect(
      -barrelHalfWidthMeters,
      front + m.length * barrelAt,
      barrelHalfWidthMeters * 2,
      m.length * barrelLength,
    );
  }

  // The buggy's frame is this fraction of its width to each side of the middle.
  const BUGGY_HALF_WIDTH = 0.36;
  // The buggy's parts, with half widths in frame half widths and the rest in lengths from the front.
  const BUGGY_FLOOR = { at: 0.08, length: 0.84, cornerMeters: 0.2 };
  const BUGGY_SEAT = { across: 0.45, at: 0.5, halfWidth: 0.32, halfLength: 0.1 };
  const BUGGY_CAGE = { halfWidth: 0.95, at: 0.3, length: 0.5, crossbarAt: 0.55, cornerMeters: 0.15 };
  const BUGGY_HOOD = { halfWidth: 0.8, at: 0.06, length: 0.2, cornerMeters: 0.15 };
  // The roll cage's tubes as a fraction of the buggy's width.
  const BUGGY_TUBE = { width: 0.045, minWidthMeters: 0.07 };

  // A part of the buggy with rounded corners, such as its floor, cage or hood.
  function buggyPart(m, part, halfWidth) {
    const top = -m.length / 2 + m.length * part.at;
    return roundRect(new Path2D(), -halfWidth, top, halfWidth * 2, m.length * part.length, part.cornerMeters);
  }

  // An open buggy: a tube roll cage over seats, with the wheels outside the frame.
  function drawBuggy(ctx, m, paint) {
    drawWheels(ctx, m, AXLES.buggy, paint);
    const color = paint(m.colors.body);
    const half = m.span * BUGGY_HALF_WIDTH;
    const front = -m.length / 2;
    fill(ctx, buggyPart(m, BUGGY_FLOOR, half), paint(lighten(m.colors.body, -DETAIL_SHADE.recess)));
    const seatX = half * BUGGY_SEAT.across;
    const seatY = front + m.length * BUGGY_SEAT.at;
    ctx.fillStyle = paint(PAINT.black);
    for (const x of [-seatX, seatX])
      ctx.fill(ellipsePath(x, seatY, half * BUGGY_SEAT.halfWidth, m.length * BUGGY_SEAT.halfLength));
    const cageHalf = half * BUGGY_CAGE.halfWidth;
    const crossbarY = front + m.length * BUGGY_CAGE.crossbarAt;
    const cage = buggyPart(m, BUGGY_CAGE, cageHalf);
    cage.moveTo(-cageHalf, crossbarY);
    cage.lineTo(cageHalf, crossbarY);
    edge(ctx, cage, color, Math.max(BUGGY_TUBE.minWidthMeters, m.span * BUGGY_TUBE.width));
    const hood = buggyPart(m, BUGGY_HOOD, half * BUGGY_HOOD.halfWidth);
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
    const lightsAt = truck ? LIGHT_BAR.onTruckAt : LIGHT_BAR.onCarAt;
    if (m.lights) drawLights(ctx, m, -m.length / 2 + m.length * lightsAt, paint);
  }

  function carSilhouette(m) {
    if (m.style !== "tank") return bodyPath(m);
    const hullLength = m.length * TANK_HULL_LENGTH;
    const p = new Path2D();
    p.addPath(
      bodyPath({ length: hullLength, span: m.span }),
      new DOMMatrix().translate(0, (m.length - hullLength) / 2),
    );
    p.rect(-GUN_HALF_WIDTH_METERS, -m.length / 2, GUN_HALF_WIDTH_METERS * 2, m.length * GUN_SHADOW_LENGTH);
    return p;
  }

  // ---- Boats ----

  // The hull's curve, with widths in half beams and the rest in lengths from the bow.
  const HULL_CURVE = { bowHalfWidth: 0.55, bowBend: 0.05, sideBend: 0.3, widestAt: 0.55, sternHalfWidth: 0.92 };
  // How far the deck sits in from the hull, as a fraction of the beam.
  const DECK_INSET = { tubes: 0.17, gunwale: 0.1 };
  const BOAT_OUTLINE_SHADE = 0.5;
  const HULL_OUTLINE_METERS = 0.06;
  const TUBE_OUTLINE_METERS = 0.05;
  const CABIN_OUTLINE_METERS = 0.04;
  // The cabin's half width as a fraction of the beam, and how many panel shades lighter than the hull it is.
  const CABIN = { halfWidth: 0.3, cornerMeters: 0.3, panelShades: 1.5 };
  // The cabin's windshield, its half width in cabin half widths and its length in boat lengths.
  const CABIN_GLASS = { halfWidth: 0.85, atMeters: 0.1, length: 0.03, minLengthMeters: 0.3, cornerMeters: 0.1 };
  // How far apart the outboard motors sit, as a fraction of the beam.
  const OUTBOARD_SPACING = 0.22;
  const OUTBOARD_METERS = { halfWidth: 0.22, insideStern: 0.15, length: 0.75 };

  function hullPath(m, inset = 0) {
    const half = m.span / 2 - inset;
    const bow = -m.length / 2 + inset;
    const stern = m.length / 2 - inset;
    const widest = bow + m.length * HULL_CURVE.widestAt;
    const bowHalf = half * HULL_CURVE.bowHalfWidth;
    const bowBend = bow + m.length * HULL_CURVE.bowBend;
    const sideBend = bow + m.length * HULL_CURVE.sideBend;
    const sternHalf = half * HULL_CURVE.sternHalfWidth;
    const p = new Path2D();
    p.moveTo(0, bow);
    p.bezierCurveTo(bowHalf, bowBend, half, sideBend, half, widest);
    p.lineTo(sternHalf, stern);
    p.lineTo(-sternHalf, stern);
    p.lineTo(-half, widest);
    p.bezierCurveTo(-half, sideBend, -bowHalf, bowBend, 0, bow);
    p.closePath();
    return p;
  }

  function drawCabin(ctx, m, paint, outlineColor) {
    const { from, to } = m.cabin;
    const half = m.span * CABIN.halfWidth;
    const top = -m.length / 2 + m.length * from;
    const cabin = roundRect(new Path2D(), -half, top, half * 2, m.length * (to - from), CABIN.cornerMeters);
    const cabinColor = paint(lighten(m.colors.body, SHADE.panel * CABIN.panelShades));
    fill(ctx, cabin, acrossGradient(ctx, half, cabinColor));
    edge(ctx, cabin, outlineColor, CABIN_OUTLINE_METERS);
    const glassHalf = half * CABIN_GLASS.halfWidth;
    const glassLength = Math.max(CABIN_GLASS.minLengthMeters, m.length * CABIN_GLASS.length);
    const { atMeters, cornerMeters } = CABIN_GLASS;
    const glass = roundRect(new Path2D(), -glassHalf, top + atMeters, glassHalf * 2, glassLength, cornerMeters);
    fill(ctx, glass, glassGradient(ctx, half, paint));
  }

  function drawBoat(ctx, m, paint) {
    const color = paint(m.colors.body);
    const outlineColor = lighten(color, -BOAT_OUTLINE_SHADE);
    const hull = hullPath(m);
    if (m.inflatable || m.tubes) {
      fill(ctx, hull, acrossGradient(ctx, m.span / 2, paint(PAINT.rubber)));
      fill(ctx, hullPath(m, m.span * DECK_INSET.tubes), paint(m.colors.deck));
      edge(ctx, hull, outlineColor, TUBE_OUTLINE_METERS);
    } else {
      fill(ctx, hull, acrossGradient(ctx, m.span / 2, color));
      edge(ctx, hull, outlineColor, HULL_OUTLINE_METERS);
      const deck = hullPath(m, m.span * DECK_INSET.gunwale);
      fill(ctx, deck, acrossGradient(ctx, m.span / 2, paint(m.colors.deck)));
    }
    if (m.cabin) drawCabin(ctx, m, paint, outlineColor);
    const spacing = m.span * OUTBOARD_SPACING;
    const motors = m.inflatable ? [0] : [-spacing, 0, spacing];
    const { halfWidth, insideStern, length } = OUTBOARD_METERS;
    ctx.fillStyle = paint(PAINT.black);
    for (const x of motors) ctx.fillRect(x - halfWidth, m.length / 2 - insideStern, halfWidth * 2, length);
  }

  // ---- Bags ----

  // The bag's corners and its rope's thickness, as fractions of its length.
  const BAG = { corner: 0.3, ropeWidth: 0.03 };
  // The rope's curve from its start through two bends to its end, as fractions of the bag's length and width.
  const ROPE_CURVE = {
    start: { x: -0.42, y: 0.05 },
    firstBend: { x: -0.1, y: -0.35 },
    secondBend: { x: 0.2, y: -0.1 },
    end: { x: 0.45, y: -0.2 },
  };

  function bagPath(m) {
    return roundRect(new Path2D(), -m.length / 2, -m.span / 2, m.length, m.span, m.length * BAG.corner);
  }

  function drawBag(ctx, m, paint) {
    fill(ctx, bagPath(m), acrossGradient(ctx, m.length / 2, paint(m.colors.body)));
    ctx.strokeStyle = paint(PAINT.rope);
    ctx.lineWidth = m.length * BAG.ropeWidth;
    const onBag = (point) => [m.length * point.x, m.span * point.y];
    ctx.beginPath();
    ctx.moveTo(...onBag(ROPE_CURVE.start));
    ctx.bezierCurveTo(...onBag(ROPE_CURVE.firstBend), ...onBag(ROPE_CURVE.secondBend), ...onBag(ROPE_CURVE.end));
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
