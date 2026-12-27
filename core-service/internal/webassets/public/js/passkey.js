// Passkeys as the browser and the server write them: ArrayBuffers here,
// base64url there. Used by the sign-in page and by js/passkeys.js.

const bytes = (text) => Uint8Array.from(atob(text.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0));
const text = (buffer) => btoa(String.fromCharCode(...new Uint8Array(buffer))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');

/** Browsers have passkeys over HTTPS and on localhost, not at a bare IP. */
export const supported = () => window.isSecureContext && !!window.PublicKeyCredential && !/^[\d.]+$|^\[/.test(location.hostname);

const withIds = (list) => (list || []).map((c) => ({ ...c, id: bytes(c.id) }));

const written = (credential, fields) => ({
    id: credential.id,
    rawId: text(credential.rawId),
    type: credential.type,
    authenticatorAttachment: credential.authenticatorAttachment || undefined,
    clientExtensionResults: credential.getClientExtensionResults(),
    response: Object.fromEntries(fields.filter((f) => credential.response[f]).map((f) => [f, text(credential.response[f])])),
});

export async function make({ publicKey }) {
    const made = await navigator.credentials.create({
        publicKey: { ...publicKey, challenge: bytes(publicKey.challenge), user: { ...publicKey.user, id: bytes(publicKey.user.id) }, excludeCredentials: withIds(publicKey.excludeCredentials) },
    });
    const out = written(made, ['clientDataJSON', 'attestationObject']);
    out.response.transports = made.response.getTransports?.() || [];
    return out;
}

export async function use({ publicKey }) {
    const signed = await navigator.credentials.get({ publicKey: { ...publicKey, challenge: bytes(publicKey.challenge), allowCredentials: withIds(publicKey.allowCredentials) } });
    return written(signed, ['clientDataJSON', 'authenticatorData', 'signature', 'userHandle']);
}
