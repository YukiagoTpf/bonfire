export interface Space {
  id: string;
  label: string;
  origin: string;
  deviceId: string;
  role: "owner" | "limited";
}

export interface DesktopState {
  active: string | null;
  spaces: Space[];
  current: Space | null;
  focused: boolean;
  route?: string;
}

export interface PairInput { address: string; code: string; pin: string }

export type WireEvent = { id: string } & (
  | { type: "open" }
  | { type: "close"; code: number }
  | { type: "message"; data: ArrayBuffer }
);

export interface DesktopBridge {
  bootstrap(): Promise<DesktopState>;
  pair(input: PairInput): Promise<unknown>;
  switchSpace(id: string): Promise<void>;
  forget(): Promise<void>;
  connection(connected: boolean, waiting: number): void;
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
