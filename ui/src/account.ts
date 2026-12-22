import { request } from "./api";

export type Scope = "full" | "chat" | "read";

export type APIKeyJSON = {
  id: string;
  name: string;
  scope: Scope;
  hint: string;
  created_at: number;
  last_used_at: number;
  expires_at: number;
  /** Only in the answer that creates or rotates the key. */
  key?: string;
};

export type AccountJSON = {
  account: boolean;
  username: string;
  totp: boolean;
  recovery_codes_left: number;
  passkeys: { id: string; name: string; created_at: number; last_used_at: number }[];
  keys: APIKeyJSON[];
  devices: { id: string; name: string; method: string; created_at: number; last_seen_at: number; current: boolean }[];
};

export const getAccount = () => request<AccountJSON>("GET", "/api/account");

export const putAccount = (username: string, password: string, current: string) =>
  request<void>("PUT", "/api/account", { username, password, current });

export const startTOTP = (current: string) => request<{ secret: string; uri: string }>("POST", "/api/account/totp", { current });

export const confirmTOTP = (code: string) => request<{ recovery_codes: string[] }>("PUT", "/api/account/totp", { code });

export const disableTOTP = (current: string) => request<void>("DELETE", "/api/account/totp", { current });

export const newRecoveryCodes = (current: string) =>
  request<{ recovery_codes: string[] }>("POST", "/api/account/recovery-codes", { current });

export const removePasskey = (id: string, current: string) =>
  request<void>("DELETE", `/api/account/passkeys/${encodeURIComponent(id)}`, { current });

export const createKey = (name: string, scope: Scope, expiresDays: number, current: string) =>
  request<APIKeyJSON>("POST", "/api/account/keys", { name, scope, expires_days: expiresDays, current });

export const rotateKey = (id: string, current: string) =>
  request<APIKeyJSON>("POST", `/api/account/keys/${encodeURIComponent(id)}/rotate`, { current });

export const revokeKey = (id: string) => request<void>("DELETE", `/api/account/keys/${encodeURIComponent(id)}`);

export const signOutDevice = (id: string) => request<void>("DELETE", `/api/account/devices/${encodeURIComponent(id)}`);
