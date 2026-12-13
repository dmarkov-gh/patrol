const ES256 = -7

type Fields = Record<string, string>

const toBytes = (text: string) =>
  Uint8Array.from(atob(text.replace(/-/g, '+').replace(/_/g, '/')), c => c.charCodeAt(0))

const toText = (bytes: ArrayBuffer) =>
  btoa(String.fromCharCode(...new Uint8Array(bytes)))
    .replace(/\+/g, '-')
    .replace(/\//g, '_')
    .replace(/=+$/, '')

const isPasskey = (c: Credential): c is PublicKeyCredential => 'response' in c

const isNew = (r: AuthenticatorResponse): r is AuthenticatorAttestationResponse =>
  'getPublicKey' in r && 'getPublicKeyAlgorithm' in r && 'getAuthenticatorData' in r

const isSigned = (r: AuthenticatorResponse): r is AuthenticatorAssertionResponse => 'signature' in r

// null when the user cancelled Face ID or it timed out.
async function asked(prompt: Promise<Credential | null>): Promise<PublicKeyCredential | null> {
  try {
    const c = await prompt
    return c && isPasskey(c) ? c : null
  } catch (e) {
    if (e instanceof Error && (e.name === 'NotAllowedError' || e.name === 'AbortError')) return null
    throw e
  }
}

// Creates the phone's passkey and answers its registration fields, or null when the user cancelled.
export async function createPasskey(o: {
  challenge: string
  rp: string
  handle: string
  name: string
}): Promise<Fields | null> {
  const c = await asked(
    navigator.credentials.create({
      publicKey: {
        challenge: toBytes(o.challenge),
        rp: { id: o.rp, name: 'patrol' },
        user: { id: toBytes(o.handle), name: o.name, displayName: o.name },
        pubKeyCredParams: [{ type: 'public-key', alg: ES256 }],
        attestation: 'none',
        authenticatorSelection: { residentKey: 'preferred', userVerification: 'required' },
      },
    }),
  )
  if (!c) return null
  const key = isNew(c.response) ? c.response.getPublicKey() : null
  if (!isNew(c.response) || !key) throw new Error('this browser does not give the public key of a passkey')
  return {
    passkey_credential: c.id,
    passkey_client: toText(c.response.clientDataJSON),
    passkey_auth: toText(c.response.getAuthenticatorData()),
    passkey_key: toText(key),
    passkey_alg: String(c.response.getPublicKeyAlgorithm()),
  }
}

// Signs an action's challenge and answers its assertion fields, or null when the user cancelled.
export async function signAction(o: { challenge: string; rp: string; credential: string }): Promise<Fields | null> {
  const c = await asked(
    navigator.credentials.get({
      publicKey: {
        challenge: toBytes(o.challenge),
        rpId: o.rp,
        allowCredentials: [{ type: 'public-key', id: toBytes(o.credential) }],
        userVerification: 'required',
      },
    }),
  )
  if (!c) return null
  if (!isSigned(c.response)) throw new Error('this browser gave no signature')
  return {
    passkey_credential: c.id,
    passkey_client: toText(c.response.clientDataJSON),
    passkey_auth: toText(c.response.authenticatorData),
    passkey_signature: toText(c.response.signature),
  }
}
