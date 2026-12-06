export interface Space {
  id: string;
  label: string;
  origin: string;
  deviceId: string;
  role: "owner" | "limited";
  /** Public certificate fingerprint of a self-signed hub (`sha256:<hex>`), when paired with one. */
  pin?: string;
}

export interface DesktopState {
  active: string | null;
  spaces: Space[];
  current: Space | null;
  attention: string[];
  relay?: string;
  focused: boolean;
  homeHub: string | null;
  local: LocalStatus;
  route?: string;
  localPairing?: PairTarget;
  /** A downloaded, verified desktop build waiting for a restart; absent from older shells. */
  update?: DesktopUpdate | null;
}

export interface DesktopUpdate {
  build: number;
  /** The shell is installing it and will quit and reopen. */
  applying: boolean;
}

export interface LocalStatus {
  state: "running" | "stopped" | "missing" | "unknown";
  version?: string;
  build?: number;
  machineId?: string;
  installed: boolean;
  running: boolean;
  ipcReachable: boolean;
  finding?: string;
  busy: boolean;
  action: LocalAction | null;
  agents?: { working: number; waiting: number };
}

export type LocalAction = "start" | "install";
export interface LocalMachineIdentity { hubId: string; machineId: string }

export interface PairTarget { address: string; pin: string }
export interface PairInput extends PairTarget { code: string }
export interface SignInTicket { id: string; code: string; qr: string; expiresAt: number }
export type SignInResult = "approved" | "denied" | "expired";

export type WireEvent = { id: string } & (
  | { type: "open" }
  | { type: "close"; code: number }
  | { type: "message"; data: ArrayBuffer }
);

export interface DesktopBridge {
  /** Absolute disk path, or an empty string for a file without one. */
  pathForFile?(file: File): string;
  bootstrap(): Promise<DesktopState>;
  pair(input: PairInput): Promise<unknown>;
  startSignIn(input: PairTarget | null): Promise<SignInTicket | null>;
  waitForSignIn(id: string): Promise<SignInResult>;
  cancelSignIn(): Promise<void>;
  switchSpace(id: string): Promise<void>;
  forget(): Promise<void>;
  connection(connected: boolean, waiting: number, localWorking?: number, localWaiting?: number): void;
  localAction(action: LocalAction): Promise<void>;
  /** Hand a link to the system browser; false when refused or it failed. Missing on older shells. */
  openExternal?(url: string): Promise<boolean>;
  /** Writes plain text to the system clipboard. Missing on older shells. */
  copyText?(text: string): Promise<boolean>;
  /** Open the native folder picker for the local machine; undefined when cancelled. Missing on older shells. */
  pickFolder?(): Promise<string | undefined>;
  /** Restart into the downloaded build; false when there is none any more. Missing on older shells. */
  applyUpdate?(): Promise<boolean>;
  onState(listener: (state: DesktopState) => void): () => void;
  onRoute(listener: (route: string) => void): () => void;
  connect(id: string): Promise<boolean>;
  send(id: string, data: Uint8Array): void;
  disconnect(id: string): void;
  onWire(listener: (event: WireEvent) => void): () => void;
}

declare global {
  interface Window {
    bonfireDesktop: DesktopBridge;
  }
}
