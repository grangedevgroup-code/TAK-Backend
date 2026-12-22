"use strict";

window.ICONS = {
  overview: "M4 4h7v7H4z M13 4h7v7h-7z M4 13h7v7H4z M13 13h7v7h-7z",
  map: "M3 6l6-2 6 2 6-2v14l-6 2-6-2-6 2z M9 4v14 M15 6v14",
  chat: "M4 5h16v11H10l-6 4z M8 9h8 M8 12h5",
  connect: "M4 4h6v6H4z M14 4h6v6h-6z M4 14h6v6H4z M14 14h2v2h-2z M18 18h2v2h-2z M14 18v2 M18 14h2",
  online:
    "M12 13.5a1.5 1.5 0 1 0 0-3 1.5 1.5 0 0 0 0 3z M8.5 8.5a5 5 0 0 0 0 7 M15.5 8.5a5 5 0 0 1 0 7 M5.6 5.6a9 9 0 0 0 0 12.8 M18.4 5.6a9 9 0 0 1 0 12.8",
  devices: "M7 3h10v18H7z M11 18h2",
  files: "M6 3h8l4 4v14H6z M14 3v4h4 M9 12h6 M9 16h6",
  missions: "M5 21V4 M5 4h13l-3 4 3 4H5",
  layers: "M12 3l9 5-9 5-9-5z M3 13l9 5 9-5 M3 17.5l9 5 9-5",
  video: "M3 6h12v12H3z M15 10l6-3v10l-6-3",
  phone: "M6 3h3.5l1.5 4.5-2.2 1.4a11 11 0 0 0 6.3 6.3l1.4-2.2 4.5 1.5V18a3 3 0 0 1-3 3A15 15 0 0 1 3 6a3 3 0 0 1 3-3z",
  mic: "M9 6a3 3 0 0 1 6 0v5a3 3 0 0 1-6 0z M5.5 11a6.5 6.5 0 0 0 13 0 M12 17.5V21 M8.5 21h7",
  screen: "M3 4h18v12H3z M8 20h8 M12 16v4 M9 10l3-3 3 3 M12 7v6",
  hangup: "M2.5 14.5c5.3-5 13.7-5 19 0l-2.3 3-4.2-1.4v-2.6a9.5 9.5 0 0 0-6 0v2.6l-4.2 1.4z",
  users: "M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8z M4 21c0-4 3.5-6.5 8-6.5s8 2.5 8 6.5",
  groups:
    "M9 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7z M2 20c0-3.5 3-5.5 7-5.5s7 2 7 5.5 M15.5 4.3a3.5 3.5 0 0 1 0 6.4 M18 14.8c2.4.7 4 2.5 4 5.2",
  links: "M10 14l4-4 M9 11l-2.5 2.5a3.5 3.5 0 0 0 5 5L14 16 M15 13l2.5-2.5a3.5 3.5 0 0 0-5-5L10 8",
  plugins: "M3 7l9-4 9 4v10l-9 4-9-4z M3 7l9 4 9-4 M12 11v10",
  settings: "M4 6h9 M17 6h3 M13 4v4 M17 4v4 M4 12h3 M11 12h9 M7 10v4 M11 10v4 M4 18h11 M19 18h1 M15 16v4 M19 16v4",
  logs: "M4 5h16 M4 10h16 M4 15h11 M4 20h7",
  tokens: "M8 16a4 4 0 1 0 0-8 4 4 0 0 0 0 8z M12 12h9 M18 12v3 M21 12v4",
  account:
    "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18z M12 12.5a3 3 0 1 0 0-6 3 3 0 0 0 0 6z M6.3 18.6c1.3-2 3.3-3.1 5.7-3.1s4.4 1.1 5.7 3.1",
  search: "M10.5 17a6.5 6.5 0 1 0 0-13 6.5 6.5 0 0 0 0 13z M15.5 15.5L21 21",
  alert: "M12 3l10 18H2z M12 10v5 M12 17v2",
  plus: "M12 5v14 M5 12h14",
  menu: "M4 6h16 M4 12h16 M4 18h16",
  signout: "M14 4h6v16h-6 M10 8l-4 4 4 4 M6 12h10",
  download: "M12 4v11 M7 10l5 5 5-5 M4 20h16",
  upload: "M12 16V5 M7 10l5-5 5 5 M4 20h16",
  check: "M5 12.5l4.5 4.5L19 7.5",
  close: "M6 6l12 12 M18 6L6 18",
  trash: "M4 7h16 M9 7V4h6v3 M6 7l1 14h10l1-14",
  edit: "M4 20h4L19 9l-4-4L4 16z M13 7l4 4",
  restart: "M20 12a8 8 0 1 1-2.4-5.7 M20 4v5h-5",
  copy: "M8 8h12v12H8z M4 16V4h12",
  send: "M4 12l16-8-6 16-3-7z M11 13l9-9",
  key: "M8 16a4 4 0 1 0 0-8 4 4 0 0 0 0 8z M12 12h9 M18 12v3 M21 12v4",
  certificate: "M4 4h16v12H4z M8 8h8 M8 11h5 M15 17.5a2 2 0 1 0 0-4 2 2 0 0 0 0 4z M14 17v4l1-1 1 1v-4",
  shield: "M12 3l8 3v6c0 4.5-3.4 8-8 9-4.6-1-8-4.5-8-9V6z",
  radio: "M6 9h12v11H6z M9 9l7-5 M12 13.5a1.5 1.5 0 1 0 0 3 1.5 1.5 0 0 0 0-3z",
  plane: "M12 3v18 M3 13l9-4 9 4 M8 21l4-2 4 2",
  pulse: "M3 12h4l3-7 4 14 3-7h4",
  cpu: "M7 7h10v10H7z M10 10h4v4h-4z M10 3v4 M14 3v4 M10 17v4 M14 17v4 M3 10h4 M3 14h4 M17 10h4 M17 14h4",
  memory: "M3 7h18v10H3z M7 11v2 M11 11v2 M15 11v2 M6 17v3 M18 17v3",
  disk: "M4 5h16v14H4z M4 14h16 M16.5 16.5h.5",
  external: "M14 4h6v6 M20 4l-9 9 M18 14v6H4V6h6",
  minus: "M5 12h14",
  fit: "M4 9V4h5 M15 4h5v5 M20 15v5h-5 M9 20H4v-5",
  pin: "M12 21s-6.5-6.2-6.5-11a6.5 6.5 0 0 1 13 0c0 4.8-6.5 11-6.5 11z M12 12.5a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5z",
  globe:
    "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18z M3 12h18 M4.5 7.5h15 M4.5 16.5h15 M12 3c-2.6 2.4-3.9 5.4-3.9 9s1.3 6.6 3.9 9 M12 3c2.6 2.4 3.9 5.4 3.9 9s-1.3 6.6-3.9 9",
  sun: "M12 16.5a4.5 4.5 0 1 0 0-9 4.5 4.5 0 0 0 0 9z M12 2v2.5 M12 19.5V22 M2 12h2.5 M19.5 12H22 M4.9 4.9l1.8 1.8 M17.3 17.3l1.8 1.8 M4.9 19.1l1.8-1.8 M17.3 6.7l1.8-1.8",
  moon: "M20 14.5A8.5 8.5 0 0 1 9.5 4 8.5 8.5 0 1 0 20 14.5z",
  chevron: "M7 10l5 5 5-5",
  battery: "M3 8h15v8H3z M21 11v2 M6 11v2",
  contacts: "M4 4h16v16H4z M12 12a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5z M7.5 17c.8-1.9 2.5-3 4.5-3s3.7 1.1 4.5 3",
  route:
    "M6 19a2 2 0 1 0 0-4 2 2 0 0 0 0 4z M18 9a2 2 0 1 0 0-4 2 2 0 0 0 0 4z M8 17h7a3 3 0 0 0 0-6H9a3 3 0 0 1 0-6h7",
  crosshair: "M12 3v5 M12 16v5 M3 12h5 M16 12h5 M12 15.5a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7z",
  shapes: "M4 4h9v9H4z M16 20a4 4 0 1 0 0-8 4 4 0 0 0 0 8z",
  ruler: "M3 16.5L16.5 3 21 7.5 7.5 21z M7 12.5l2 2 M10 9.5l2 2 M13 6.5l2 2",
  trail: "M4 20h.01 M8 16.5h.01 M12 13h.01 M16 9.5h.01 M20 6h.01",
  "nav-map": "M2 21.5l6-2.5 8 2.5 6-2.5",
  "nav-calls": "M15 3.5a6 6 0 0 1 5.5 5.5 M15 7a2.5 2.5 0 0 1 2 2",
  "nav-devices": "M15.5 2v5",
};

// Solid shapes drawn with the even-odd rule, so inner shapes cut holes; an icon may have both an outline and a solid part.
window.ICON_FILLS = {
  "nav-map":
    "M12 2a6 6 0 0 0-6 6c0 4.5 6 11 6 11s6-6.5 6-11a6 6 0 0 0-6-6z M12 10.3a2.3 2.3 0 1 0 0-4.6 2.3 2.3 0 0 0 0 4.6z",
  "nav-overview": "M3 3h8v8H3z M13 3h8v8h-8z M3 13h8v8H3z M13 13h8v8h-8z",
  "nav-chat": "M3 4h18v12H10l-5 4.5V16H3z M7 9h2v2H7z M11 9h2v2h-2z M15 9h2v2h-2z",
  "nav-calls":
    "M6 3h3.5l1.5 4.5-2.2 1.4a11 11 0 0 0 6.3 6.3l1.4-2.2 4.5 1.5V18a3 3 0 0 1-3 3A15 15 0 0 1 3 6a3 3 0 0 1 3-3z",
  "nav-devices": "M7 7h11v15H7z M9 9.5h7v4H9z M9.5 16h6v1.5h-6z M9.5 18.5h6V20h-6z",
  "nav-shared": "M2.5 4h19v4.5h-19z M4 10h16v10H4z M9 12.5h6v2H9z",
  "nav-plugins": "M12 2.5l8 4-8 4-8-4z M3.5 8l7.5 3.8V21l-7.5-3.8z M20.5 8L13 11.8V21l7.5-3.8z",
  "nav-admin":
    "M9.5 4.8L9.8 1.8h4.4l.3 3a7.6 7.6 0 0 1 .8.4l2.4-1.9 3 3-1.9 2.4a7.6 7.6 0 0 1 .4.8l3 .3v4.4l-3 .3a7.6 7.6 0 0 1-.4.8l1.9 2.4-3 3-2.4-1.9a7.6 7.6 0 0 1-.8.4l-.3 3H9.8l-.3-3a7.6 7.6 0 0 1-.8-.4l-2.4 1.9-3-3 1.9-2.4a7.6 7.6 0 0 1-.4-.8l-3-.3V9.8l3-.3a7.6 7.6 0 0 1 .4-.8L3.3 6.3l3-3 2.4 1.9a7.6 7.6 0 0 1 .8-.4z M12 8.7a3.3 3.3 0 1 0 0 6.6 3.3 3.3 0 1 0 0-6.6z",
};

const DEFAULT_SIZE_PX = 18;

function iconPath(ns, d, isSolid) {
  const path = document.createElementNS(ns, "path");
  path.setAttribute("d", d);
  if (isSolid) {
    path.setAttribute("fill", "currentColor");
    path.setAttribute("fill-rule", "evenodd");
    path.setAttribute("stroke", "none");
  }
  return path;
}

window.icon = function (name, size) {
  const ns = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(ns, "svg");
  const s = String(size || DEFAULT_SIZE_PX);
  svg.setAttribute("width", s);
  svg.setAttribute("height", s);
  svg.setAttribute("viewBox", "0 0 24 24");
  svg.setAttribute("fill", "none");
  svg.setAttribute("stroke", "currentColor");
  svg.setAttribute("stroke-width", "1.75");
  svg.setAttribute("stroke-linecap", "square");
  svg.setAttribute("stroke-linejoin", "miter");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("focusable", "false");
  svg.setAttribute("class", "icon");
  const outline = window.ICONS[name];
  const solid = window.ICON_FILLS[name];
  if (outline || !solid) svg.append(iconPath(ns, outline || window.ICONS.overview, false));
  if (solid) svg.append(iconPath(ns, solid, true));
  return svg;
};
