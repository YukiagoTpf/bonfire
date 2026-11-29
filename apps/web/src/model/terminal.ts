export interface TerminalSize {
  cols: number;
  rows: number;
}

export interface TerminalAccess {
  mirror: boolean;
  control: boolean;
  focus: boolean;
}

export const NO_TERMINAL: TerminalAccess = { mirror: false, control: false, focus: false };

export interface TerminalFrame extends TerminalSize {
  full: boolean;
  data: Uint8Array;
}

export interface TerminalStatus {
  mode: "connecting" | "offline" | "mirror" | "control" | "busy" | "taken" | "unsupported" | "ended";
  driver?: string;
  reason?: string;
  ready?: boolean;
  error?: string;
}

export interface TerminalListener {
  frame(frame: TerminalFrame): void;
  reset(): void;
  status(status: TerminalStatus): void;
}

export interface TerminalConnection {
  take(size: TerminalSize, force?: boolean): Promise<void>;
  release(): void;
  resize(size: TerminalSize): void;
  scroll(lines: number): void;
  input(text: string): void;
  visibility(visible: boolean): void;
  retry(): void;
  close(): void;
}

export interface ReturnedToComputer {
  focused: boolean;
  handedBack: number;
  released: boolean;
}
