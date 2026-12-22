// The browser side of passkeys. The server speaks JSON with base64url for
// binary fields; the browser wants and returns ArrayBuffers.
import { request } from "./api";

export function toBase64url(data: ArrayBuffer): string {
  let text = "";
  for (const byte of new Uint8Array(data)) text += String.fromCharCode(byte);
  return btoa(text).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

export function fromBase64url(text: string): ArrayBuffer {
  const binary = atob(text.replace(/-/g, "+").replace(/_/g, "/"));
  const out = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) out[i] = binary.charCodeAt(i);
  return out.buffer;
}

/** Whether this browser and address can use passkeys at all. */
export function passkeysSupported(): boolean {
  const host = window.location.hostname;
  const isIP = /^[\d.]+$/.test(host) || host.startsWith("[");
  return typeof window.PublicKeyCredential === "function" && window.isSecureContext && !isIP;
}

type Descriptor = { type: "public-key"; id: string; transports?: AuthenticatorTransport[] };

const descriptors = (list?: Descriptor[]) => list?.map((d) => ({ ...d, id: fromBase64url(d.id) }));

type CreationJSON = Omit<PublicKeyCredentialCreationOptions, "challenge" | "user" | "excludeCredentials"> & {
  challenge: string;
  user: { id: string; name: string; displayName: string };
  excludeCredentials?: Descriptor[];
};

type AssertionJSON = Omit<PublicKeyCredentialRequestOptions, "challenge" | "allowCredentials"> & {
  challenge: string;
  allowCredentials?: Descriptor[];
};

export async function addPasskey(current: string, name: string): Promise<void> {
  const { id, publicKey } = await request<{ id: string; publicKey: CreationJSON }>("POST", "/api/account/passkeys/options", { current });
  const made = (await navigator.credentials.create({
    publicKey: {
      ...publicKey,
      challenge: fromBase64url(publicKey.challenge),
      user: { ...publicKey.user, id: fromBase64url(publicKey.user.id) },
      excludeCredentials: descriptors(publicKey.excludeCredentials),
    },
  })) as PublicKeyCredential | null;
  if (!made) throw new Error("No passkey was created.");
  const response = made.response as AuthenticatorAttestationResponse;
  await request<void>("POST", "/api/account/passkeys", {
    id,
    name,
    credential: {
      id: made.id,
      rawId: toBase64url(made.rawId),
      type: made.type,
      clientExtensionResults: made.getClientExtensionResults(),
      response: {
        clientDataJSON: toBase64url(response.clientDataJSON),
        attestationObject: toBase64url(response.attestationObject),
        transports: response.getTransports?.() ?? [],
      },
    },
  });
}

export async function passkeyLogin(): Promise<void> {
  const { id, publicKey } = await request<{ id: string; publicKey: AssertionJSON }>("POST", "/api/auth/passkey/options");
  const got = (await navigator.credentials.get({
    publicKey: {
      ...publicKey,
      challenge: fromBase64url(publicKey.challenge),
      allowCredentials: descriptors(publicKey.allowCredentials),
    },
  })) as PublicKeyCredential | null;
  if (!got) throw new Error("No passkey was chosen.");
  const response = got.response as AuthenticatorAssertionResponse;
  await request<void>("POST", "/api/auth/passkey/login", {
    id,
    credential: {
      id: got.id,
      rawId: toBase64url(got.rawId),
      type: got.type,
      clientExtensionResults: got.getClientExtensionResults(),
      response: {
        clientDataJSON: toBase64url(response.clientDataJSON),
        authenticatorData: toBase64url(response.authenticatorData),
        signature: toBase64url(response.signature),
        userHandle: response.userHandle ? toBase64url(response.userHandle) : null,
      },
    },
  });
}
