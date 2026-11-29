import { createContext, use } from "react";

/**
 * Who this page is paired as, for the 管理 page's 「移除 Firelink」: only the
 * real app provides it (src/app/App.tsx). The gallery has none, and the row
 * is not there (ui-guidelines 1.11).
 */
export interface Account {
  /** Revokes this browser on the hub; rejects with what went wrong (5.4). */
  signOut: () => Promise<void>;
}

export const AccountContext = createContext<Account | null>(null);

export function useAccount(): Account | null {
  return use(AccountContext);
}
