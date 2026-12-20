// The presentation model printed by `takt panel --json VIEW`, defined in
// extensions/herdr/model.go and dashboard.go. Only the fields drawn here.

export const views = ["fleet", "accounts"] as const;
export type View = (typeof views)[number];

export interface Meter {
  name: string;
  used: number;
  hint?: string;
  tooltip?: string;
  markers?: { name: string; used: number }[];
}

export interface Stat {
  name: string;
  value: string;
  hint?: string;
  samples?: [number, number][];
}

export interface DetailCard {
  title: string;
  hint?: string;
  lines?: string[];
  rings?: Meter[];
  cores?: number[];
}

export interface VRAMBar {
  name: string;
  number?: number;
  total_mb: number;
  used_mb: number;
  held_mb?: number;
  usage_only?: boolean;
  reserved?: boolean;
}

export interface Capability {
  key: string;
  label: string;
  on: boolean;
  why_not?: string;
}

export interface MachinePanel {
  vram?: VRAMBar[];
  busy: number;
  free: number;
  reserved_cpu?: number;
  reserved_mem?: number;
  cpu_live?: boolean;
  mem_live?: boolean;
  cpu_pressure?: number;
  os: string;
  budget?: number;
  pressure?: string[];
  online: boolean;
  coordinator: boolean;
  overflow?: boolean;
  paused: boolean;
  interactive: boolean;
  auto_sleep: boolean;
  submit: boolean;
  sleep_block?: string;
  can_wake?: boolean;
  upgrade?: string;
  needs?: string[];
  readiness?: string[];
  metrics?: DetailCard[];
  runs?: Capability[];
  keep_cores: number;
  keep_mem: number;
  sleep_after: number;
}

export interface JobDetails {
  has_command?: boolean;
  requested_by?: string;
  submitter?: string;
  project?: string;
  features?: string[];
  vm?: string;
  pin?: string;
  step?: string;
  shares?: string;
  requeues?: number;
  cores?: number;
  asked_cores?: number;
  memory?: number;
  gpu?: number;
  peak_mem_mb?: number;
  peak_gpu_mem_mb?: number;
  avg_cpu_cores?: number;
  created?: number;
  started?: number;
  ended?: number;
  sizing?: string;
  clamp?: string;
}

export interface Row {
  title: string;
  subtitle?: string;
  name?: string;
  detail?: string;
  hint?: string;
  badge?: string;
  highlight?: boolean;
  warning?: string;
  kind?: "machine" | "job" | "queue" | "recent" | "event";
  id?: string;
  at?: number;
  group?: number;
  machine?: string;
  priority?: string;
  who?: string;
  tags?: string[];
  facts?: string[];
  exit_code?: number;
  retryable?: boolean;
  wait_short?: string;
  cpu?: number;
  memory?: number;
  cores?: number;
  total_mb?: number;
  measured_cpu?: boolean;
  measured_mem?: boolean;
  job?: JobDetails;
  host?: MachinePanel;
  stats?: Stat[];
  meters?: Meter[];
  credits?: number;
  provider?: string;
  account?: string;
  switch?: boolean;
  reauth?: boolean;
  auto?: boolean;
  impact?: string;
}

export interface Permission {
  id: string;
  name: string;
  supported: boolean;
  skip: boolean;
}

export interface Snapshot {
  view: View;
  summary: string;
  rows: Row[];
  empty?: string;
  demo?: boolean;
  wait?: string;
  log?: Row[];
  admin?: boolean;
  panel_actions?: boolean;
  taught?: boolean;
  started?: boolean;
  pending_pairs?: number;
  draining?: boolean;
  git_fix?: string;
  other_fleets?: string[];
  permissions?: Permission[];
}

export function isSnapshot(value: unknown): value is Snapshot {
  const v = value as Snapshot | null;
  return typeof v === "object" && v !== null && views.includes(v.view) && Array.isArray(v.rows);
}
