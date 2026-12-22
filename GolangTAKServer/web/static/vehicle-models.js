(function () {
  "use strict";

  // ATAK's vehicle models with their real sizes in meters, their colors and the shape each one is drawn with.

  const PAINT = {
    white: "#e8ebee",
    silver: "#c3c8ce",
    lightGray: "#a9afb6",
    gray: "#7f868e",
    blueGray: "#66768a",
    darkGray: "#4a4f56",
    black: "#25282d",
    olive: "#4d5a3b",
    green: "#5a7350",
    darkGreen: "#3c4a35",
    tan: "#b39b72",
    sand: "#c8b48c",
    red: "#b8261f",
    orange: "#df5f26",
    yellow: "#f0cf1e",
    blue: "#2f5597",
    glass: "#1d2a36",
    tire: "#1b1c1e",
    rubber: "#5e6166",
    rope: "#b79a5f",
    lightRed: "#d8312b",
    lightBlue: "#2f6ad8",
  };

  // Shapes shared by aircraft of one kind, with lengths as fractions of the aircraft's length and spans of its span.
  const PLANE_SHAPES = {
    airliner: {
      body: 0.085,
      nose: 0.09,
      tailCone: 0.24,
      wing: { at: 0.36, root: 0.2, tip: 0.055, sweep: 33 },
      tail: { at: 0.83, span: 0.34, root: 0.1, tip: 0.04, sweep: 36 },
      canopy: "airliner",
    },
    widebody: {
      body: 0.09,
      nose: 0.08,
      tailCone: 0.22,
      wing: { at: 0.35, root: 0.19, tip: 0.05, sweep: 35 },
      tail: { at: 0.84, span: 0.34, root: 0.1, tip: 0.04, sweep: 37 },
      canopy: "airliner",
    },
    rearJet: {
      body: 0.09,
      nose: 0.11,
      tailCone: 0.3,
      wing: { at: 0.4, root: 0.19, tip: 0.06, sweep: 30 },
      tail: { at: 0.86, span: 0.36, root: 0.1, tip: 0.05, sweep: 38, high: true },
      canopy: "airliner",
    },
    lifter: {
      body: 0.12,
      nose: 0.08,
      tailCone: 0.26,
      wing: { at: 0.34, root: 0.17, tip: 0.065, sweep: 25, high: true },
      tail: { at: 0.85, span: 0.37, root: 0.1, tip: 0.05, sweep: 30, high: true },
      canopy: "airliner",
    },
    turboprop: {
      body: 0.11,
      nose: 0.08,
      tailCone: 0.25,
      wing: { at: 0.36, root: 0.13, tip: 0.06, sweep: 4, high: true },
      tail: { at: 0.84, span: 0.38, root: 0.12, tip: 0.06, sweep: 12 },
      canopy: "airliner",
    },
    lowProp: {
      body: 0.1,
      nose: 0.1,
      tailCone: 0.27,
      wing: { at: 0.36, root: 0.14, tip: 0.06, sweep: 3 },
      tail: { at: 0.85, span: 0.36, root: 0.11, tip: 0.06, sweep: 10 },
      canopy: "airliner",
    },
    fighter: {
      body: 0.11,
      nose: 0.2,
      tailCone: 0.06,
      wing: { at: 0.42, root: 0.33, tip: 0.06, sweep: 42 },
      tail: { at: 0.83, span: 0.45, root: 0.14, tip: 0.05, sweep: 40 },
      fins: 2,
      canopy: "fighter",
    },
  };

  // Builds an aircraft entry from its length, wingspan and height in meters, a shared shape and its own changes.
  function plane(name, length, span, height, shape, look) {
    const base = PLANE_SHAPES[shape];
    const spec = Object.assign({ group: "Aircraft", kind: "plane", name, length, span, height }, base, look);
    spec.wing = Object.assign({}, base.wing, look && look.wing);
    spec.tail = Object.assign({}, base.tail, look && look.tail);
    spec.colors = Object.assign({ body: PAINT.white, accent: null, stripe: null }, look && look.colors);
    return spec;
  }

  // Builds a helicopter entry from its fuselage length, rotor diameter and height in meters.
  function heli(name, length, rotor, height, look) {
    const base = {
      group: "Aircraft",
      kind: "heli",
      name,
      length,
      span: rotor,
      height,
      blades: 4,
      body: 0.17,
      boom: 0.45,
    };
    const spec = Object.assign(base, look);
    spec.colors = Object.assign({ body: PAINT.darkGray, accent: null }, look && look.colors);
    return spec;
  }

  function car(name, length, width, height, look) {
    const spec = Object.assign({ group: "Automobiles", kind: "car", name, length, span: width, height }, look);
    spec.colors = Object.assign({ body: PAINT.silver, roof: null }, look && look.colors);
    return spec;
  }

  function boat(name, length, beam, height, look) {
    const spec = Object.assign({ group: "Maritime", kind: "boat", name, length, span: beam, height }, look);
    spec.colors = Object.assign({ body: PAINT.darkGray, deck: PAINT.gray }, look && look.colors);
    return spec;
  }

  const JETS_2 = [{ at: 0.34, kind: "jet" }];
  const JETS_4 = [
    { at: 0.38, kind: "jet" },
    { at: 0.66, kind: "jet" },
  ];
  const PROPS_2 = [{ at: 0.3, kind: "prop" }];
  const PROPS_4 = [
    { at: 0.27, kind: "prop" },
    { at: 0.55, kind: "prop" },
  ];
  const WHITE_BLUE = { body: PAINT.white, stripe: PAINT.blue, accent: PAINT.blue };
  const MILITARY_GRAY = { body: PAINT.gray };
  const COAST_GUARD = { body: PAINT.white, stripe: PAINT.orange };

  const MODELS = [
    plane("A-10", 16.26, 17.53, 4.47, "lowProp", {
      body: 0.1,
      nose: 0.14,
      tailCone: 0.2,
      wing: { at: 0.4, root: 0.19, tip: 0.1, sweep: 0 },
      tail: { at: 0.86, span: 0.34, root: 0.1, tip: 0.08, sweep: 0 },
      rearEngines: { count: 2, at: 0.62, offset: 1.25 },
      fins: 2,
      finsAtTips: true,
      canopy: "fighter",
      colors: MILITARY_GRAY,
    }),
    heli("AH-1", 13.6, 14.6, 4.4, { body: 0.08, stubs: 3.3, blades: 4, colors: { body: PAINT.darkGray } }),
    heli("AH-6", 7.0, 8.3, 2.5, { body: 0.2, boom: 0.42, blades: 5, colors: { body: PAINT.black } }),
    heli("AH-64", 15.5, 14.6, 3.9, { body: 0.11, stubs: 5.2, blades: 4, colors: { body: PAINT.olive } }),
    heli("AS-350", 10.9, 10.69, 3.1, { body: 0.18, blades: 3, colors: { body: PAINT.white, accent: PAINT.blue } }),
    plane("ATR-42", 22.67, 24.57, 7.6, "turboprop", { engines: PROPS_2, tail: { high: true } }),
    plane("AV-8B", 14.12, 9.25, 3.55, "fighter", {
      body: 0.13,
      nose: 0.18,
      wing: { at: 0.4, root: 0.3, tip: 0.08, sweep: 36, high: true },
      fins: 1,
      colors: { body: PAINT.blueGray },
    }),
    plane("B-350", 14.22, 17.65, 4.37, "lowProp", { engines: PROPS_2, tail: { high: true } }),
    plane("B-52", 48.5, 56.4, 12.4, "widebody", {
      body: 0.06,
      nose: 0.07,
      wing: { at: 0.32, root: 0.17, tip: 0.06, sweep: 36, high: true },
      tail: { at: 0.86, span: 0.28, root: 0.1, tip: 0.04 },
      engines: [
        { at: 0.3, kind: "pair" },
        { at: 0.58, kind: "pair" },
      ],
      canopy: "fighter",
      colors: MILITARY_GRAY,
    }),
    plane("B-707", 46.6, 44.4, 12.9, "airliner", {
      engines: JETS_4,
      colors: { body: PAINT.white, stripe: PAINT.gray },
    }),
    plane("B-727", 46.7, 32.9, 10.4, "rearJet", {
      rearEngines: { count: 3, at: 0.8, offset: 1.7 },
      colors: { body: PAINT.white, stripe: PAINT.gray },
    }),
    plane("B-737", 33.6, 35.8, 12.5, "airliner", { engines: JETS_2, colors: { body: PAINT.white, stripe: PAINT.red } }),
    plane("B-747", 70.6, 64.4, 19.4, "widebody", {
      engines: JETS_4,
      hump: 0.32,
      colors: { body: PAINT.white, stripe: PAINT.red, accent: PAINT.red },
    }),
    plane("B-757", 47.3, 38.05, 13.6, "airliner", { engines: JETS_2 }),
    plane("C-130", 29.8, 40.4, 11.6, "turboprop", { engines: PROPS_4, colors: MILITARY_GRAY }),
    plane("C-141", 51.3, 48.8, 12.0, "lifter", { engines: JETS_4, colors: MILITARY_GRAY }),
    plane("C-145", 13.1, 22.06, 4.9, "turboprop", {
      engines: PROPS_2,
      fins: 2,
      finsAtTips: true,
      colors: { body: PAINT.lightGray },
    }),
    plane("C-146", 21.1, 20.98, 7.2, "turboprop", { engines: PROPS_2, tail: { high: true } }),
    plane("C-17", 53.0, 51.75, 16.8, "lifter", { engines: JETS_4, colors: MILITARY_GRAY }),
    plane("C-20", 25.3, 23.7, 7.4, "rearJet", { rearEngines: { count: 2, at: 0.74, offset: 1.6 }, colors: WHITE_BLUE }),
    plane("C-208", 11.46, 15.88, 4.32, "turboprop", { engines: [], nosePropeller: true }),
    plane("C-27", 22.7, 28.7, 9.64, "turboprop", { engines: PROPS_2, colors: MILITARY_GRAY }),
    plane("C-32", 47.3, 38.05, 13.6, "airliner", { engines: JETS_2, colors: WHITE_BLUE }),
    plane("C-337", 9.07, 11.63, 2.79, "turboprop", {
      body: 0.14,
      wing: { at: 0.36, root: 0.13, tip: 0.1, sweep: 0 },
      tail: { at: 0.88, span: 0.36, root: 0.08, tip: 0.08, sweep: 0 },
      booms: 1.55,
      nosePropeller: true,
      engines: [],
    }),
    plane("C-40", 33.6, 35.8, 12.5, "airliner", { engines: JETS_2, colors: WHITE_BLUE }),
    plane("C-5", 75.3, 67.9, 19.8, "lifter", { engines: JETS_4, colors: MILITARY_GRAY }),
    plane("CASA-212", 16.2, 20.28, 6.6, "turboprop", { engines: PROPS_2, colors: { body: PAINT.lightGray } }),
    plane("CASA-235", 21.4, 25.81, 8.18, "turboprop", { engines: PROPS_2, colors: { body: PAINT.lightGray } }),
    heli("CH-46E", 13.66, 15.24, 5.1, { tandem: true, body: 0.16, blades: 3, colors: { body: PAINT.gray } }),
    heli("CH-47", 15.9, 18.29, 5.7, { tandem: true, body: 0.21, blades: 3, colors: { body: PAINT.olive } }),
    {
      group: "Aircraft",
      kind: "tiltrotor",
      name: "CV-22",
      length: 17.5,
      span: 25.8,
      height: 6.7,
      rotor: 11.6,
      colors: { body: PAINT.gray },
    },
    plane("DC-10", 55.5, 47.35, 17.7, "widebody", { engines: JETS_2, tailEngine: true }),
    plane("DHC-6", 15.77, 19.81, 5.9, "turboprop", {
      engines: PROPS_2,
      colors: { body: PAINT.white, stripe: PAINT.red },
    }),
    plane("EA-6B", 17.98, 16.15, 4.95, "fighter", {
      body: 0.12,
      nose: 0.16,
      wing: { at: 0.38, root: 0.26, tip: 0.1, sweep: 25 },
      tail: { at: 0.84, span: 0.36, root: 0.12, tip: 0.05, sweep: 35 },
      fins: 1,
      colors: MILITARY_GRAY,
    }),
    plane("EMB-314", 11.38, 11.14, 3.97, "lowProp", {
      body: 0.12,
      nosePropeller: true,
      engines: [],
      canopy: "fighter",
      colors: { body: PAINT.darkGray },
    }),
    plane("EP-3", 35.6, 30.4, 10.3, "lowProp", {
      engines: PROPS_4,
      tail: { at: 0.82 },
      colors: { body: PAINT.lightGray },
    }),
    {
      group: "Aircraft",
      kind: "stealth",
      name: "F-117",
      length: 20.09,
      span: 13.2,
      height: 3.78,
      colors: { body: PAINT.black },
    },
    plane("F-15", 19.43, 13.05, 5.63, "fighter", { colors: MILITARY_GRAY }),
    plane("F-16", 15.06, 9.96, 4.88, "fighter", {
      wing: { at: 0.44, root: 0.33, tip: 0.07, sweep: 40 },
      fins: 1,
      colors: { body: PAINT.lightGray },
    }),
    plane("F-18", 18.31, 13.62, 4.88, "fighter", { wing: { sweep: 28, root: 0.27 }, colors: MILITARY_GRAY }),
    plane("F-22", 18.92, 13.56, 5.08, "fighter", { wing: { root: 0.38, tip: 0.07, sweep: 42 }, colors: MILITARY_GRAY }),
    plane("F-35", 15.67, 10.7, 4.38, "fighter", {
      wing: { root: 0.36, tip: 0.1, sweep: 34 },
      colors: { body: PAINT.darkGray },
    }),
    plane("F-4E", 19.2, 11.7, 5.0, "fighter", {
      wing: { at: 0.42, root: 0.3, tip: 0.1, sweep: 45 },
      fins: 1,
      colors: { body: PAINT.blueGray },
    }),
    plane("HC-144A", 21.4, 25.81, 8.18, "turboprop", { engines: PROPS_2, colors: COAST_GUARD }),
    plane("HC-27J", 22.7, 28.7, 9.64, "turboprop", { engines: PROPS_2, colors: COAST_GUARD }),
    heli("HH-53", 20.47, 22.02, 7.6, { body: 0.17, blades: 6, colors: { body: PAINT.gray } }),
    heli("HH-60", 15.26, 16.36, 5.1, { body: 0.15, blades: 4, colors: { body: PAINT.red, accent: PAINT.white } }),
    plane("KC-10", 55.35, 50.4, 17.7, "widebody", { engines: JETS_2, tailEngine: true, colors: MILITARY_GRAY }),
    plane("KC-130", 29.8, 40.4, 11.6, "turboprop", { engines: PROPS_4, colors: MILITARY_GRAY }),
    plane("KC-135", 41.53, 39.88, 12.7, "airliner", { engines: JETS_4, colors: MILITARY_GRAY }),
    plane("KC-46", 50.5, 48.1, 15.9, "airliner", { engines: JETS_2, colors: MILITARY_GRAY }),
    plane("L-100", 34.37, 40.4, 11.6, "turboprop", { engines: PROPS_4 }),
    plane("L-1011", 54.17, 47.35, 16.9, "widebody", { engines: JETS_2, tailEngine: true }),
    plane("M-28", 13.1, 22.06, 4.9, "turboprop", { engines: PROPS_2, fins: 2, finsAtTips: true }),
    heli("MH-6", 7.0, 8.3, 2.5, { body: 0.2, boom: 0.42, blades: 5, colors: { body: PAINT.black } }),
    heli("MH-65", 11.63, 11.94, 3.8, { body: 0.19, blades: 4, colors: { body: PAINT.orange, accent: PAINT.white } }),
    plane("MQ-1", 8.22, 14.8, 2.1, "lowProp", {
      body: 0.11,
      nose: 0.16,
      wing: { at: 0.42, root: 0.1, tip: 0.05, sweep: 0 },
      tail: { at: 0.86, span: 0.38, root: 0.1, tip: 0.06, sweep: 20 },
      pusher: true,
      engines: [],
      canopy: "none",
      colors: { body: PAINT.lightGray },
    }),
    plane("MQ-9", 11.0, 20.0, 3.8, "lowProp", {
      body: 0.1,
      nose: 0.14,
      wing: { at: 0.42, root: 0.09, tip: 0.04, sweep: 0 },
      tail: { at: 0.85, span: 0.3, root: 0.1, tip: 0.06, sweep: 25 },
      pusher: true,
      engines: [],
      canopy: "none",
      colors: { body: PAINT.gray },
    }),
    plane("OV-10", 12.67, 12.19, 4.62, "turboprop", {
      body: 0.11,
      wing: { at: 0.34, root: 0.13, tip: 0.13, sweep: 0 },
      tail: { at: 0.9, span: 0.36, root: 0.08, tip: 0.08, sweep: 0 },
      booms: 1.5,
      engines: [{ at: 0.25, kind: "prop" }],
      canopy: "fighter",
      colors: { body: PAINT.darkGreen },
    }),
    plane("P-3", 35.6, 30.4, 10.3, "lowProp", {
      engines: PROPS_4,
      tail: { at: 0.8 },
      colors: { body: PAINT.lightGray },
    }),
    plane("PC-12", 14.4, 16.28, 4.27, "lowProp", {
      nosePropeller: true,
      engines: [],
      tail: { high: true },
      colors: { body: PAINT.blueGray },
    }),
    plane("RQ-21", 2.5, 4.9, 0.6, "lowProp", {
      body: 0.14,
      wing: { at: 0.32, root: 0.16, tip: 0.1, sweep: 0 },
      tail: { at: 0.88, span: 0.4, root: 0.08, tip: 0.08, sweep: 0 },
      booms: 0.55,
      pusher: true,
      engines: [],
      canopy: "none",
      colors: { body: PAINT.lightGray },
    }),
    heli("SH-3D", 16.7, 18.9, 5.1, { body: 0.18, blades: 5, colors: { body: PAINT.gray } }),
    heli("UH-1", 12.7, 14.63, 4.4, { body: 0.16, blades: 2, colors: { body: PAINT.olive } }),
    heli("UH-60", 15.26, 16.36, 5.1, { body: 0.15, blades: 4, colors: { body: PAINT.black } }),
    plane("VC-25", 70.6, 59.6, 19.3, "widebody", { engines: JETS_4, hump: 0.32, colors: WHITE_BLUE }),
    plane("VC-32", 47.3, 38.05, 13.6, "airliner", { engines: JETS_2, colors: WHITE_BLUE }),
    heli("VH-3D", 16.7, 18.9, 5.1, { body: 0.18, blades: 5, colors: { body: PAINT.darkGreen, accent: PAINT.white } }),
    heli("VH-60N", 15.26, 16.36, 5.1, {
      body: 0.15,
      blades: 4,
      colors: { body: PAINT.darkGreen, accent: PAINT.white },
    }),

    car("15 PAX Van", 5.85, 2.0, 2.4, { style: "van", colors: { body: PAINT.white } }),
    car("Ambulance", 6.5, 2.3, 2.8, { style: "box", lights: true, colors: { body: PAINT.white, stripe: PAINT.red } }),
    car("Coach Bus", 13.7, 2.6, 3.7, { style: "bus", colors: { body: PAINT.white } }),
    car("DAGOR", 4.6, 2.03, 1.9, { style: "buggy", colors: { body: PAINT.tan } }),
    car("Fire Truck", 10.5, 2.5, 3.3, { style: "ladder", lights: true, colors: { body: PAINT.red } }),
    car("HMMWV", 4.57, 2.16, 2.23, { style: "hmmwv", colors: { body: PAINT.tan } }),
    car("Limousine", 6.7, 2.0, 1.5, { style: "limo", colors: { body: PAINT.black } }),
    car("M-113", 4.86, 2.69, 2.5, { style: "apc", colors: { body: PAINT.olive } }),
    car("M-1A2", 9.77, 3.66, 2.44, { style: "tank", colors: { body: PAINT.sand } }),
    car("M-939", 7.7, 2.47, 3.0, { style: "cargo", colors: { body: PAINT.olive } }),
    car("NTV", 5.2, 1.95, 1.9, { style: "suv", camo: true, colors: { body: PAINT.green } }),
    car("R-11", 10.0, 2.5, 3.2, { style: "tanker", colors: { body: PAINT.darkGreen } }),
    car("RZR", 3.0, 1.6, 1.9, { style: "buggy", colors: { body: PAINT.black } }),
    car("School Bus", 12.2, 2.4, 3.2, { style: "bus", colors: { body: PAINT.yellow, roof: PAINT.yellow } }),
    car("Squad Car", 5.1, 1.9, 1.5, { style: "sedan", lights: true, colors: { body: PAINT.black, roof: PAINT.white } }),
    car("Stryker", 6.95, 2.72, 2.64, { style: "stryker", colors: { body: PAINT.green } }),
    car("Suburban", 5.7, 2.0, 1.9, { style: "suv", colors: { body: PAINT.silver } }),
    car("Truck", 5.9, 2.03, 1.95, { style: "pickup", colors: { body: PAINT.silver } }),

    boat("CCA", 12.4, 3.0, 2.6, { cabin: [0.32, 0.55], colors: { body: PAINT.black, deck: PAINT.darkGray } }),
    boat("CCH", 18.3, 4.6, 3.5, { cabin: [0.26, 0.6], colors: { body: PAINT.black, deck: PAINT.darkGray } }),
    boat("CCM", 18.3, 4.4, 3.3, { cabin: [0.28, 0.58], colors: { body: PAINT.darkGray, deck: PAINT.gray } }),
    boat("CRRC", 4.7, 1.9, 0.6, { inflatable: true, colors: { body: PAINT.rubber, deck: PAINT.darkGray } }),
    boat("RIB", 11.0, 3.2, 2.0, {
      tubes: true,
      cabin: [0.42, 0.62],
      colors: { body: PAINT.lightGray, deck: PAINT.gray },
    }),

    { group: "Other", kind: "bag", name: "MFB", length: 2.0, span: 2.0, height: 0.8, colors: { body: PAINT.black } },
  ];

  const GROUPS = ["Aircraft", "Automobiles", "Maritime", "Other"];

  window.VehicleModels = { PAINT: PAINT, MODELS: MODELS, GROUPS: GROUPS };
})();
