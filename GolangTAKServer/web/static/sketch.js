(function () {
  "use strict";

  // Earth radius in meters, the same sphere the server measures ranges and bearings on.
  const EARTH_RADIUS_M = 6371008.8;
  const FULL_TURN_DEGREES = 360;

  // How each drawing kind is drawn: a fixed number of taps, taps until finished, or drags.
  const TOOLS = {
    rectangle: { taps: 2 },
    polygon: { minPoints: 3 },
    line: { minPoints: 2 },
    freehand: { drags: true },
    circle: { taps: 2 },
    ellipse: { taps: 3 },
    "range-ring": { taps: 2 },
    "range-bearing": { taps: 2 },
    route: { minPoints: 2 },
  };

  // Drawings that enclose an area and so can be filled.
  const CLOSED_KINDS = ["rectangle", "polygon", "circle", "ellipse", "range-ring"];

  const toRadians = (degrees) => (degrees * Math.PI) / 180;
  const toDegrees = (radians) => (radians * 180) / Math.PI;
  const normalizeDegrees = (degrees) => ((degrees % FULL_TURN_DEGREES) + FULL_TURN_DEGREES) % FULL_TURN_DEGREES;

  // Great circle distance in meters between two [lat, lon] points.
  function distanceMeters(a, b) {
    const dLat = toRadians(b[0] - a[0]);
    const dLon = toRadians(b[1] - a[1]);
    const h = Math.sin(dLat / 2) ** 2 + Math.cos(toRadians(a[0])) * Math.cos(toRadians(b[0])) * Math.sin(dLon / 2) ** 2;
    return 2 * EARTH_RADIUS_M * Math.asin(Math.sqrt(Math.min(1, h)));
  }

  // True bearing in degrees from one [lat, lon] point toward another.
  function bearingDegrees(a, b) {
    const p1 = toRadians(a[0]);
    const p2 = toRadians(b[0]);
    const dLon = toRadians(b[1] - a[1]);
    const y = Math.sin(dLon) * Math.cos(p2);
    const x = Math.cos(p1) * Math.sin(p2) - Math.sin(p1) * Math.cos(p2) * Math.cos(dLon);
    return normalizeDegrees(toDegrees(Math.atan2(y, x)));
  }

  // How far a point lies to the side of a line through the center along the given bearing.
  function sideOffsetMeters(center, axisBearing, p) {
    const offBearing = toRadians(bearingDegrees(center, p) - axisBearing);
    return Math.abs(distanceMeters(center, p) * Math.sin(offBearing));
  }

  // The four corners of the box with two opposite corners at a and b, going around.
  function boxCorners(a, b) {
    return [a, [a[0], b[1]], b, [b[0], a[1]]];
  }

  function pathLength(points) {
    let total = 0;
    for (let i = 1; i < points.length; i++) total += distanceMeters(points[i - 1], points[i]);
    return total;
  }

  // One drawing in progress, built from taps or drags on the map.
  class Sketch {
    constructor(kind, look) {
      this.kind = kind;
      this.tool = TOOLS[kind];
      this.look = look;
      this.points = [];
      this.lines = [];
      this.stroke = null;
      this.hoverPoint = null;
    }

    get drags() {
      return Boolean(this.tool.drags);
    }

    // Adds a tapped point and says whether a fixed-tap tool now has all its points.
    tap(lat, lon) {
      if (this.drags) return false;
      this.points.push([lat, lon]);
      return Boolean(this.tool.taps) && this.points.length >= this.tool.taps;
    }

    hover(lat, lon) {
      this.hoverPoint = [lat, lon];
    }

    startStroke(lat, lon) {
      this.stroke = [[lat, lon]];
      this.lines.push(this.stroke);
    }

    extendStroke(lat, lon) {
      if (this.stroke) this.stroke.push([lat, lon]);
    }

    endStroke() {
      if (this.stroke && this.stroke.length < 2) this.lines.pop();
      this.stroke = null;
    }

    undo() {
      if (this.drags) this.lines.pop();
      else this.points.pop();
    }

    isEmpty() {
      return this.drags ? this.lines.length === 0 : this.points.length === 0;
    }

    // Says whether there is enough to save, for tools finished by hand.
    ready() {
      if (this.drags) return this.lines.length > 0;
      if (this.tool.taps) return this.points.length >= this.tool.taps;
      return this.points.length >= this.tool.minPoints;
    }

    // Points drawn so far plus the pointer, so the drawing follows the pointer before the next tap.
    withHover() {
      const fixed = this.tool.taps && this.points.length >= this.tool.taps;
      return this.hoverPoint && !fixed && !this.drags ? [...this.points, this.hoverPoint] : this.points;
    }

    // The geometry the server needs for this drawing, in the units its drawing request uses.
    geometry(points) {
      const pts = points || this.points;
      if (this.kind === "freehand") return this.lines.length ? { lines: this.lines.map((line) => line.slice()) } : null;
      if (this.kind === "rectangle") return pts.length >= 2 ? { points: boxCorners(pts[0], pts[1]) } : null;
      if (this.kind === "circle" || this.kind === "range-ring") {
        return pts.length >= 2 ? { points: [pts[0]], radius: distanceMeters(pts[0], pts[1]) } : null;
      }
      if (this.kind === "ellipse") {
        if (pts.length < 2) return null;
        const angle = bearingDegrees(pts[0], pts[1]);
        const radius = distanceMeters(pts[0], pts[1]);
        const minor = pts.length >= 3 ? sideOffsetMeters(pts[0], angle, pts[2]) : radius / 2;
        return { points: [pts[0]], radius: radius, minor: Math.max(minor, 1), angle: angle };
      }
      if (this.kind === "range-bearing") return pts.length >= 2 ? { points: [pts[0], pts[1]] } : null;
      return pts.length ? { points: pts.slice() } : null;
    }

    // A marker the map draws like a saved drawing, following the pointer, or null before there is a shape.
    preview(shownBearing) {
      const g = this.geometry(this.withHover());
      if (!g) return null;
      const shape = {
        kind: this.kind,
        points: g.points,
        lines: g.lines,
        radius: g.radius,
        minor: g.minor,
        angle: g.angle,
        closed: CLOSED_KINDS.includes(this.kind),
        route: this.kind === "route",
        stroke: this.look.stroke,
        fill: this.look.fill,
        width: this.look.width,
        dash: this.look.dash,
        labels: true,
      };
      if (this.kind === "polygon" && g.points.length < 3) shape.closed = false;
      if (this.kind === "range-bearing") {
        shape.range = distanceMeters(g.points[0], g.points[1]);
        shape.bearing = bearingDegrees(g.points[0], g.points[1]);
        shape.shownBearing = shownBearing ? shownBearing(shape.bearing) : shape.bearing;
        shape.northRef = this.look.northRef;
        shape.units = this.look.units;
      }
      const at = g.points ? g.points[0] : g.lines[0][0];
      return { uid: "sketch", lat: at[0], lon: at[1], shape: shape };
    }

    // Points the map marks with handles: every tap, and the start of each stroke.
    handles() {
      if (this.drags) return this.lines.map((line) => line[0]);
      return this.points;
    }

    // Lengths and sizes of the drawing so far, for the readout while drawing.
    measure() {
      const pts = this.withHover();
      const g = this.geometry(pts);
      if (!g) return {};
      if (g.radius) return { radius: g.radius, minor: g.minor };
      if (this.kind === "range-bearing")
        return { range: distanceMeters(pts[0], pts[1]), bearing: bearingDegrees(pts[0], pts[1]) };
      if (g.lines) return { length: g.lines.reduce((sum, line) => sum + pathLength(line), 0) };
      const closed = this.kind === "rectangle" || this.kind === "polygon";
      const ring = closed && g.points.length > 2 ? [...g.points, g.points[0]] : g.points;
      return { length: pathLength(ring), closed: closed };
    }
  }

  window.MapSketch = {
    TOOLS: TOOLS,
    Sketch: Sketch,
    distanceMeters: distanceMeters,
    bearingDegrees: bearingDegrees,
    normalizeDegrees: normalizeDegrees,
  };
})();
