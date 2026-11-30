// The roadmap's one content list (step 12, scale-proof "Roadmap page"): item ids by section; the
// names and reasons are in messages (roadmap.items.<id>, roadmap.limits.<id>) in RO and EN. No item
// links to a screen: none of them exists yet.
export const ROADMAP = {
  next: ["G6", "redisCluster", "events", "providers", "rpsScaling"],
  cut: ["B8", "B9", "D10", "F9", "G7", "H4"],
  out: ["J1", "J2", "J3", "J4"],
  // Short forms of the "Known limits (prototype)" recorded in the step 9 to 12 designs.
  limits: ["aiFallback", "aiRateLimits", "aiBudget", "aiMcp", "lottery", "codes", "autoscaling", "loadTests"],
} as const;
