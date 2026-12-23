(function () {
  "use strict";

  // Draws points the way ATAK draws them: team contacts, mission points, spot map items, CASEVAC and iconset icons.

  const TEAM_COLORS = {
    white: "#ffffff",
    yellow: "#ffff00",
    orange: "#ff7700",
    magenta: "#ff00ff",
    red: "#ff0000",
    maroon: "#800000",
    purple: "#800080",
    "dark blue": "#000080",
    blue: "#0000ff",
    cyan: "#00ffff",
    teal: "#008080",
    green: "#00ff00",
    "dark green": "#008000",
    brown: "#a0714f",
  };
  const ROLE_MARKS = {
    "team lead": "TL",
    hq: "HQ",
    sniper: "S",
    medic: "+",
    "forward observer": "FO",
    rto: "R",
    k9: "K9",
  };
  const OUTLINE = "#111111";
  const WHITE = "#ffffff";
  const RADIUS_PX = { contact: 8, spot: 6, ring: 8.5, square: 8, casevac: 10, dot: 5, waypoint: 4, center: 5 };
  const ICON_BOX_PX = 22;
  const SHADE_FRACTION = 0.3;
  const MIN_MOVING_SPEED_MPS = 0.5;
  const COURSE_WEDGE = { gap: 1, length: 7, halfWidth: 4 };
  const NORTH_FROM_EAST_DEGREES = 90;
  const CHANNEL_MAX = 255;
  const OUTLINE_WIDTH_PX = 1.5;
  const FRAME_WIDTH_PX = 2.5;
  // How far text sits below the middle baseline.
  const TEXT_DROP_PX = 0.5;
  // Where the light spot sits on a contact's circle, as fractions of the radius.
  const CONTACT_LIGHT = { offset: 0.35, radius: 0.2 };
  // The cross on a medic, with its arm as a fraction of the radius.
  const MEDIC_CROSS = { arm: 0.62, halfThicknessPx: 1.2 };
  // The stripe on a contact, with its reach as a fraction of the radius.
  const MANUAL_STRIPE = { reach: 0.7, borderWidthPx: 3 };
  // The CASEVAC cross as fractions of the radius, and the white border around the red disc.
  const CASEVAC = { crossArm: 0.62, crossHalfThickness: 0.2, borderPx: 1.5 };
  // The parts of the drawn markers in pixels from the point they mark.
  const FLAG_PX = { poleLeft: 5, poleBottom: 9, top: 10, length: 14, tipAbove: 5.5, clothBottomAbove: 1 };
  const CAMERA_PX = { left: 9, top: 5, width: 13, height: 10, labelAbove: 6 };
  const CAMERA_LENS_PX = { left: 4, right: 9, halfNeck: 1, halfHeight: 5 };
  const CAMERA_SCREEN_PX = { left: 6.5, top: 2.5, width: 8, height: 5 };
  const BINOCULARS_PX = { outer: 8, inner: 2.5, top: 6, tubeWidth: 5.5, tubeHeight: 6, labelAbove: 7 };
  const BINOCULARS_BRIDGE_PX = { left: 2.5, top: 4, width: 5, height: 3 };
  const BINOCULARS_LENS_PX = { across: 5.2, below: 2, rimRadius: 4.6, glassRadius: 2.6 };
  const LABEL = {
    font: "600 11px 'Atkinson Hyperlegible Next', system-ui, sans-serif",
    padX: 4,
    height: 15,
    gap: 3,
    radius: 3,
    background: "rgba(0,0,0,0.62)",
    text: WHITE,
  };
  const ICON_URL = "/Marti/api/icon/";
  const icons = new Map();

  const toRadians = (degrees) => (degrees * Math.PI) / 180;

  function teamColor(team) {
    return (
      TEAM_COLORS[
        String(team || "")
          .trim()
          .toLowerCase()
      ] || TEAM_COLORS.white
    );
  }

  // Turns an ATAK color, a signed 32-bit ARGB number, into a CSS color.
  function argbToCss(value) {
    const n = Number(value);
    if (!Number.isInteger(n)) return "";
    const u = n >>> 0;
    const alpha = ((u >>> 24) & 0xff) / CHANNEL_MAX;
    return "rgba(" + ((u >>> 16) & 0xff) + "," + ((u >>> 8) & 0xff) + "," + (u & 0xff) + "," + alpha.toFixed(2) + ")";
  }

  function isWhite(color) {
    return !color || /^rgba\(255,255,255,1(\.00)?\)$/.test(color) || color.toLowerCase() === WHITE;
  }

  // Returns a hex color darkened toward black by a fraction.
  function darker(hex, fraction) {
    const n = parseInt(hex.slice(1), 16);
    const channel = (shift) => Math.round(((n >> shift) & 0xff) * (1 - fraction));
    return "rgb(" + channel(16) + "," + channel(8) + "," + channel(0) + ")";
  }

  // Says how ATAK draws a point, or null when it is a plain 2525 symbol or dot.
  function styleOf(v, options) {
    const type = v.type || "";
    const usersAsSymbols = Boolean(options && options.usersAsSymbols);
    const icon = v.icon || "";
    if (icon.startsWith("COT_MAPPING_SPOTMAP/")) {
      const value = icon.split("/").pop();
      if (value === "LABEL") return { kind: "text", color: v.color };
      return { kind: "spot", color: argbToCss(value) || v.color };
    }
    const withoutIcon = typeStyleOf(v, type, usersAsSymbols);
    if (icon && !icon.startsWith("COT_MAPPING"))
      return { kind: "icon", path: icon, color: v.color, fallback: withoutIcon };
    return withoutIcon;
  }

  // With users shown as symbols, ATAK draws a TAK user's 2525 symbol instead of a team circle.
  function typeStyleOf(v, type, usersAsSymbols) {
    if (v.box) return { kind: "box" };
    if (type.startsWith("b-r-f-h-c")) return { kind: "casevac" };
    if (v.team && type.startsWith("a-") && !usersAsSymbols) return { kind: "contact" };
    if (type.startsWith("b-m-p-c-cp")) return { kind: "control" };
    if (type.startsWith("b-m-p-c-ip")) return { kind: "initial" };
    if (type.startsWith("b-m-p-w")) return { kind: "waypoint" };
    if (type.startsWith("b-m-p-s-p-loc")) return { kind: "sensor" };
    if (type.startsWith("b-m-p-s-p-op")) return { kind: "observation" };
    if (type.startsWith("b-m-p")) return { kind: "dot", color: v.color };
    return null;
  }

  // Draws a point and returns how far above it the label goes, or null when this module did not draw it.
  function draw(ctx, style, m, x, y, redraw) {
    const v = m.v || {};
    switch (style.kind) {
      case "icon": {
        const top = drawIcon(ctx, style, x, y, redraw);
        if (top !== null) return { top: top };
        return style.fallback ? draw(ctx, style.fallback, m, x, y, redraw) : null;
      }
      case "text":
        drawLabel(ctx, m.label, x, y + LABEL.height / 2, { text: isWhite(style.color) ? WHITE : style.color });
        return { top: 0, named: true };
      case "box":
        drawLabel(ctx, m.label, x, y + LABEL.height / 2, { background: v.box.background, text: v.box.text });
        return { top: 0, named: true };
      case "contact":
        return { top: contact(ctx, x, y, v) };
      case "spot":
      case "dot":
        return { top: disc(ctx, x, y, style.kind === "spot" ? RADIUS_PX.spot : RADIUS_PX.dot, style.color || WHITE) };
      case "casevac":
        return { top: casevac(ctx, x, y) };
      case "control":
        return { top: ring(ctx, x, y) };
      case "initial":
        return { top: square(ctx, x, y) };
      case "waypoint":
        return { top: flag(ctx, x, y) };
      case "sensor":
        return { top: camera(ctx, x, y) };
      case "observation":
        return { top: binoculars(ctx, x, y) };
    }
    return null;
  }

  // Says whether an item is moving fast enough for ATAK to point an arrowhead along its course.
  function isMoving(v) {
    return Number.isFinite(v.course) && v.speed > MIN_MOVING_SPEED_MPS;
  }

  function disc(ctx, x, y, r, color) {
    ctx.beginPath();
    ctx.arc(x, y, r, 0, Math.PI * 2);
    ctx.fillStyle = color;
    ctx.fill();
    ctx.lineWidth = OUTLINE_WIDTH_PX;
    ctx.strokeStyle = OUTLINE;
    ctx.stroke();
    return r;
  }

  function contact(ctx, x, y, v) {
    const r = RADIUS_PX.contact;
    const color = teamColor(v.team);
    if (isMoving(v)) courseWedge(ctx, x, y, r, v.course, color);
    ctx.beginPath();
    ctx.arc(x, y, r, 0, Math.PI * 2);
    const lightOffset = r * CONTACT_LIGHT.offset;
    const shade = ctx.createRadialGradient(x - lightOffset, y - lightOffset, r * CONTACT_LIGHT.radius, x, y, r);
    shade.addColorStop(0, color);
    shade.addColorStop(1, darker(color, SHADE_FRACTION));
    ctx.fillStyle = shade;
    ctx.fill();
    ctx.lineWidth = OUTLINE_WIDTH_PX;
    ctx.strokeStyle = OUTLINE;
    ctx.stroke();
    if ((v.how || "").startsWith("h-")) manualStripe(ctx, x, y, r);
    const mark =
      ROLE_MARKS[
        String(v.role || "")
          .trim()
          .toLowerCase()
      ];
    if (mark === "+") cross(ctx, x, y, r * MEDIC_CROSS.arm, MEDIC_CROSS.halfThicknessPx, OUTLINE);
    else if (mark) roleText(ctx, mark, x, y);
    return r;
  }

  // A diagonal stripe marks a contact whose position was typed in rather than taken from GPS.
  function manualStripe(ctx, x, y, r) {
    const reach = r * MANUAL_STRIPE.reach;
    ctx.beginPath();
    ctx.moveTo(x - reach, y + reach);
    ctx.lineTo(x + reach, y - reach);
    ctx.lineCap = "round";
    ctx.lineWidth = MANUAL_STRIPE.borderWidthPx;
    ctx.strokeStyle = "rgba(255,255,255,0.55)";
    ctx.stroke();
    ctx.lineWidth = 1;
    ctx.strokeStyle = OUTLINE;
    ctx.stroke();
  }

  function roleText(ctx, mark, x, y) {
    ctx.font = (mark.length > 1 ? "700 8px " : "700 10px ") + "'Atkinson Hyperlegible Next', system-ui, sans-serif";
    ctx.textAlign = "center";
    ctx.textBaseline = "middle";
    ctx.fillStyle = OUTLINE;
    ctx.fillText(mark, x, y + TEXT_DROP_PX);
  }

  function cross(ctx, x, y, arm, halfThickness, color) {
    ctx.fillStyle = color;
    ctx.fillRect(x - halfThickness, y - arm, halfThickness * 2, arm * 2);
    ctx.fillRect(x - arm, y - halfThickness, arm * 2, halfThickness * 2);
  }

  function courseWedge(ctx, x, y, r, course, color) {
    const a = toRadians(course - NORTH_FROM_EAST_DEGREES);
    const along = (d) => [x + Math.cos(a) * d, y + Math.sin(a) * d];
    const [bx, by] = along(r + COURSE_WEDGE.gap);
    const [tx, ty] = along(r + COURSE_WEDGE.gap + COURSE_WEDGE.length);
    const side = [-Math.sin(a) * COURSE_WEDGE.halfWidth, Math.cos(a) * COURSE_WEDGE.halfWidth];
    ctx.beginPath();
    ctx.moveTo(tx, ty);
    ctx.lineTo(bx + side[0], by + side[1]);
    ctx.lineTo(bx - side[0], by - side[1]);
    ctx.closePath();
    ctx.fillStyle = color;
    ctx.fill();
    ctx.lineWidth = 1;
    ctx.strokeStyle = OUTLINE;
    ctx.stroke();
  }

  // Returns how far a frame reaches from its center toward a compass course, so a wedge starts outside it.
  function frameReach(frame, course) {
    const a = toRadians(course - NORTH_FROM_EAST_DEGREES);
    const across = Math.abs(Math.cos(a));
    const down = Math.sin(a);
    const upOrDown = down < 0 ? -frame.top : frame.bottom;
    const toSide = across > 0 ? frame.w / across : Infinity;
    const toTopOrBottom = down !== 0 ? upOrDown / Math.abs(down) : Infinity;
    return Math.min(toSide, toTopOrBottom);
  }

  function casevac(ctx, x, y) {
    const r = RADIUS_PX.casevac;
    const outerRadius = r + CASEVAC.borderPx;
    disc(ctx, x, y, outerRadius, WHITE);
    ctx.beginPath();
    ctx.arc(x, y, r, 0, Math.PI * 2);
    ctx.fillStyle = "#e00000";
    ctx.fill();
    cross(ctx, x, y, r * CASEVAC.crossArm, r * CASEVAC.crossHalfThickness, WHITE);
    return outerRadius;
  }

  function ring(ctx, x, y) {
    ctx.beginPath();
    ctx.arc(x, y, RADIUS_PX.ring, 0, Math.PI * 2);
    ctx.lineWidth = FRAME_WIDTH_PX;
    ctx.strokeStyle = "#00ff00";
    ctx.stroke();
    return RADIUS_PX.ring + 1;
  }

  function square(ctx, x, y) {
    const half = RADIUS_PX.square;
    ctx.lineWidth = FRAME_WIDTH_PX;
    ctx.strokeStyle = "#000080";
    ctx.strokeRect(x - half, y - half, half * 2, half * 2);
    return half + 1;
  }

  function flag(ctx, x, y) {
    const pole = x - FLAG_PX.poleLeft;
    const top = y - FLAG_PX.top;
    ctx.beginPath();
    ctx.moveTo(pole, y + FLAG_PX.poleBottom);
    ctx.lineTo(pole, top);
    ctx.lineWidth = OUTLINE_WIDTH_PX;
    ctx.strokeStyle = "#a0a0a0";
    ctx.stroke();
    ctx.beginPath();
    ctx.moveTo(pole, top);
    ctx.lineTo(pole + FLAG_PX.length, y - FLAG_PX.tipAbove);
    ctx.lineTo(pole, y - FLAG_PX.clothBottomAbove);
    ctx.closePath();
    ctx.fillStyle = "#2fbf2f";
    ctx.fill();
    ctx.lineWidth = 1;
    ctx.strokeStyle = "#145214";
    ctx.stroke();
    return FLAG_PX.top;
  }

  function camera(ctx, x, y) {
    ctx.lineJoin = "round";
    ctx.lineWidth = OUTLINE_WIDTH_PX;
    ctx.strokeStyle = WHITE;
    ctx.fillStyle = "#1b1b1b";
    ctx.beginPath();
    ctx.rect(x - CAMERA_PX.left, y - CAMERA_PX.top, CAMERA_PX.width, CAMERA_PX.height);
    const lens = CAMERA_LENS_PX;
    ctx.moveTo(x + lens.left, y - lens.halfNeck);
    ctx.lineTo(x + lens.right, y - lens.halfHeight);
    ctx.lineTo(x + lens.right, y + lens.halfHeight);
    ctx.lineTo(x + lens.left, y + lens.halfNeck);
    ctx.closePath();
    ctx.fill();
    ctx.stroke();
    const screen = CAMERA_SCREEN_PX;
    ctx.fillStyle = "#d8d8d8";
    ctx.fillRect(x - screen.left, y - screen.top, screen.width, screen.height);
    return CAMERA_PX.labelAbove;
  }

  function binoculars(ctx, x, y) {
    ctx.fillStyle = "#151515";
    ctx.strokeStyle = WHITE;
    ctx.lineWidth = 1;
    ctx.beginPath();
    const { outer, inner, top, tubeWidth, tubeHeight } = BINOCULARS_PX;
    const bridge = BINOCULARS_BRIDGE_PX;
    ctx.rect(x - outer, y - top, tubeWidth, tubeHeight);
    ctx.rect(x + inner, y - top, tubeWidth, tubeHeight);
    ctx.rect(x - bridge.left, y - bridge.top, bridge.width, bridge.height);
    ctx.fill();
    const lens = BINOCULARS_LENS_PX;
    for (const side of [-1, 1]) {
      ctx.beginPath();
      ctx.arc(x + side * lens.across, y + lens.below, lens.rimRadius, 0, Math.PI * 2);
      ctx.fillStyle = "#151515";
      ctx.fill();
      ctx.stroke();
      ctx.beginPath();
      ctx.arc(x + side * lens.across, y + lens.below, lens.glassRadius, 0, Math.PI * 2);
      ctx.fillStyle = WHITE;
      ctx.fill();
    }
    return BINOCULARS_PX.labelAbove;
  }

  // Returns the URL of an iconset icon on this server from an ATAK iconsetpath of uid/group/name or uid/name.
  function iconUrl(path) {
    const parts = path.split("/").filter(Boolean);
    if (parts.length < 2 || parts.length > 3) return "";
    const [uid, group, name] = parts.length === 3 ? parts : [parts[0], "_", parts[1]];
    return ICON_URL + [uid, group, name].map(encodeURIComponent).join("/");
  }

  // Draws an iconset icon tinted with the marker color, as ATAK does, and returns its half height or null if missing.
  function drawIcon(ctx, style, x, y, redraw) {
    const entry = iconEntry(style.path, redraw);
    if (entry.state !== "ok") return entry.state === "loading" && !style.fallback ? 0 : null;
    const img = tinted(entry, style.color);
    const scale = ICON_BOX_PX / Math.max(entry.img.naturalWidth, entry.img.naturalHeight, 1);
    const w = entry.img.naturalWidth * scale,
      h = entry.img.naturalHeight * scale;
    ctx.drawImage(img, x - w / 2, y - h / 2, w, h);
    return h / 2;
  }

  function iconEntry(path, redraw) {
    let entry = icons.get(path);
    if (entry) return entry;
    entry = { state: "loading", img: new Image(), tints: new Map() };
    icons.set(path, entry);
    const url = iconUrl(path);
    if (!url) {
      entry.state = "failed";
      return entry;
    }
    entry.img.onload = () => {
      entry.state = "ok";
      if (redraw) redraw();
    };
    entry.img.onerror = () => {
      entry.state = "failed";
      if (redraw) redraw();
    };
    entry.img.src = url;
    return entry;
  }

  // Multiplies an icon by a color, so white parts take the color and black parts stay black, as ATAK tints icons.
  function tinted(entry, color) {
    if (isWhite(color)) return entry.img;
    const cached = entry.tints.get(color);
    if (cached) return cached;
    const canvas = document.createElement("canvas");
    canvas.width = entry.img.naturalWidth;
    canvas.height = entry.img.naturalHeight;
    const g = canvas.getContext("2d");
    g.drawImage(entry.img, 0, 0);
    g.globalCompositeOperation = "multiply";
    g.fillStyle = color;
    g.fillRect(0, 0, canvas.width, canvas.height);
    g.globalCompositeOperation = "destination-in";
    g.drawImage(entry.img, 0, 0);
    entry.tints.set(color, canvas);
    return canvas;
  }

  function labelBox(ctx, text, x, bottom) {
    ctx.font = LABEL.font;
    const w = ctx.measureText(text).width + LABEL.padX * 2;
    return { x0: x - w / 2, y0: bottom - LABEL.height, x1: x + w / 2, y1: bottom };
  }

  // Draws a name in ATAK's label box, centered on x with its bottom edge at the given height.
  function drawLabel(ctx, text, x, bottom, colors) {
    if (!text) return null;
    const box = labelBox(ctx, text, x, bottom);
    ctx.beginPath();
    ctx.roundRect(box.x0, box.y0, box.x1 - box.x0, LABEL.height, LABEL.radius);
    ctx.fillStyle = (colors && colors.background) || LABEL.background;
    ctx.fill();
    ctx.fillStyle = (colors && colors.text) || LABEL.text;
    ctx.textAlign = "center";
    ctx.textBaseline = "middle";
    ctx.fillText(text, x, bottom - LABEL.height / 2 + TEXT_DROP_PX);
    return box;
  }

  window.TakPoints = {
    LABEL: LABEL,
    RADIUS_PX: RADIUS_PX,
    teamColor: teamColor,
    argbToCss: argbToCss,
    styleOf: styleOf,
    draw: draw,
    disc: disc,
    courseWedge: courseWedge,
    frameReach: frameReach,
    isMoving: isMoving,
    labelBox: labelBox,
    drawLabel: drawLabel,
    iconUrl: iconUrl,
  };
})();
