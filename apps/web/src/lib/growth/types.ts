// Step 10's shapes from the core (organiser-dashboard, promoter-hub, audience, webhooks, payouts):
// what the Studio screens and their live islands read. Amounts are minor units of one currency.

export type Figures = { orders: number; tickets: number; grossMinor: number; feeMinor: number; netMinor: number; discountMinor: number };
export type Row = Figures & { key: string };
export type PromoterRow = Figures & { promoterId: string; name: string; kind: string };

export type SalesSummary = {
  eventId: string;
  currency: "RON" | "EUR";
  includesSimulated: boolean;
  sales: Figures;
  upgrades: Figures;
  resale: Figures;
  simulated: Figures;
  byProduct: Row[];
  byDay: Row[];
  byShop: Row[];
  promoters: PromoterRow[];
  states: Record<string, number>;
  updatedAt: string;
};

export type PromoCode = {
  id: string;
  code: string;
  kind: "discount" | "access";
  promoterId?: string;
  percentBps?: number;
  amountMinor?: number;
  productIds: string[];
  shop?: string;
  unlockProductIds: string[];
  maxUses?: number;
  uses: number;
  startsAt?: string;
  endsAt?: string;
  disabled: boolean;
};

export type PromoLink = { id: string; promoterId: string; slug: string; shop?: string };

export type Promoter = {
  id: string;
  eventId: string;
  name: string;
  kind: "influencer" | "promoter" | "partner";
  commissionBps: number;
  codes: PromoCode[];
  links: PromoLink[];
  orders: number;
  tickets: number;
  netMinor: number;
  simulatedOrders: number;
  simulatedTickets: number;
  simulatedNetMinor: number;
  commissionMinor: number;
  markedPaidMinor: number;
  owedMinor: number;
  statsLink: boolean;
};

export type Buyer = {
  email: string;
  name: string;
  account: boolean;
  orders: number;
  spentRonMinor: number;
  spentEurMinor: number;
  lastOrderAt: string;
  marketing: boolean;
  consentAt?: string;
  consentText?: { ro: string; en: string };
};

export type AudiencePage = { buyers: Buyer[]; next: string };

export type Payout = { weekStart: string; weekEnd: string; currency: "RON" | "EUR"; netMinor: number; orders: number; status: "scheduled" | "paid_simulated"; adjusts?: string };

export type WebhookAttempt = { at: string; status: number; error?: string; ms: number };
export type WebhookDelivery = {
  id: string;
  eventId: string;
  eventType: string;
  state: "pending" | "delivered" | "failed";
  attempts: number;
  nextAt?: string;
  lastStatus?: number;
  lastError?: string;
  log: WebhookAttempt[];
  createdAt: string;
  deliveredAt?: string;
};
export type WebhookEndpoint = {
  id: string;
  url: string;
  eventTypes: string[];
  state: "active" | "disabled";
  consecutiveFailures: number;
  disabledReason?: string;
  previousSecretUntil?: string;
  createdAt: string;
  deliveries: WebhookDelivery[];
  sink?: { eventId: string; eventType: string; verified: boolean; receivedAt: string }[];
};
