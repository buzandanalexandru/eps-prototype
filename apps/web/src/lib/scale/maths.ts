// The scaling maths on /scale (step 12, scale-proof "Scaling maths to 100k in 10 minutes"). Every
// result is Calculated from the Measured per-pod numbers in content/scale-results.json and the
// assumptions below, all of which the page shows.

export type MathsInput = {
  fans: number; // fans arriving for the sale
  windowSeconds: number; // the time they buy in
  peakFactor: number; // planning peak over the average order rate
  headroom: number; // share of a pod's measured maximum we plan to use
  pollSeconds: number; // how often a waiting fan polls its place
  joinBurstSeconds: number; // the opening burst: every fan joins within this time
  botShare: number; // share of waiting-room traffic from bots (gateway only: bots never reach checkout)
  core: { maxOrdersPerSecond: number; requestsPerOrder: number };
  gateway: { maxRequestsPerSecond: number; redisOpsPerRequest: number };
  redis: { opsPerCpuSecond: number }; // one Redis is single-threaded: about one CPU
  database: { ordersPerCpuSecond: number; maxCpus: number }; // one Postgres primary scales only up, to maxCpus
  admissionPerSecond?: number; // the waiting room's rate dial; defaults to the core's safe rate
};

export type Maths = {
  averageOrdersPerSecond: number;
  peakOrdersPerSecond: number;
  coreRequestsPerSecond: number;
  corePodCapacity: number; // requests a second one core pod is planned for (max × headroom)
  corePods: number;
  pollRequestsPerSecond: number;
  joinRequestsPerSecond: number;
  gatewayRequestsPerSecond: number; // polls + opening burst, bots added
  gatewayPodCapacity: number;
  gatewayPods: number;
  admissionPerSecond: number;
  databaseOrdersPerSecond: number; // what one primary of the assumed largest size can pay a second
  queueClearMinutes: number;
  redisOpsPerSecond: number;
  redisCpus: number; // how many single-threaded Redis nodes the gateway's peak needs
  databaseCpus: number; // Postgres CPUs for the peak order rate
  databaseOver: boolean; // the peak needs more than the assumed largest primary
  binding: "redis" | "database" | "pods";
};

const up = (x: number) => Math.ceil(x - 1e-9);

export function scaleMaths(i: MathsInput): Maths {
  const averageOrdersPerSecond = i.fans / i.windowSeconds;
  const peakOrdersPerSecond = averageOrdersPerSecond * i.peakFactor;
  const coreRequestsPerSecond = peakOrdersPerSecond * i.core.requestsPerOrder;
  const corePodCapacity = i.core.maxOrdersPerSecond * i.core.requestsPerOrder * i.headroom;
  const corePods = up(coreRequestsPerSecond / corePodCapacity);
  const pollRequestsPerSecond = i.fans / i.pollSeconds;
  const joinRequestsPerSecond = i.fans / i.joinBurstSeconds;
  const gatewayRequestsPerSecond = (pollRequestsPerSecond + joinRequestsPerSecond) / (1 - i.botShare);
  const gatewayPodCapacity = i.gateway.maxRequestsPerSecond * i.headroom;
  const gatewayPods = up(gatewayRequestsPerSecond / gatewayPodCapacity);
  // The safe dial is the lower of what the core pods and what the assumed largest Postgres can pay:
  // adding core pods does not help once the database binds.
  const databaseOrdersPerSecond = Math.floor(i.database.maxCpus * i.database.ordersPerCpuSecond);
  const admissionPerSecond =
    i.admissionPerSecond ?? Math.min(Math.floor(corePods * i.core.maxOrdersPerSecond * i.headroom), databaseOrdersPerSecond);
  const queueClearMinutes = i.fans / admissionPerSecond / 60;
  const redisOpsPerSecond = gatewayRequestsPerSecond * i.gateway.redisOpsPerRequest;
  const redisCpus = redisOpsPerSecond / i.redis.opsPerCpuSecond;
  const databaseCpus = peakOrdersPerSecond / i.database.ordersPerCpuSecond;
  // Pods scale out; the shared parts do not: one Redis runs its commands on one CPU, and one
  // Postgres primary only grows up to its largest size. The first shared part past its ceiling binds.
  const redisLoad = redisCpus / 1;
  const databaseLoad = databaseCpus / i.database.maxCpus;
  const databaseOver = databaseLoad > 1;
  const binding = redisLoad <= 1 && databaseLoad <= 1 ? "pods" : redisLoad >= databaseLoad ? "redis" : "database";
  return {
    averageOrdersPerSecond,
    peakOrdersPerSecond,
    coreRequestsPerSecond,
    corePodCapacity,
    corePods,
    pollRequestsPerSecond,
    joinRequestsPerSecond,
    gatewayRequestsPerSecond,
    gatewayPodCapacity,
    gatewayPods,
    admissionPerSecond,
    databaseOrdersPerSecond,
    queueClearMinutes,
    redisOpsPerSecond,
    redisCpus,
    databaseCpus,
    databaseOver,
    binding,
  };
}
