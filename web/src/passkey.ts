export interface PublicKeyCredentialDescriptorJSON {
  id: string;
  type: PublicKeyCredentialType;
  transports?: AuthenticatorTransport[];
}

export interface PasskeyCreationOptionsJSON {
  rp: { id?: string; name: string };
  user: { id: string; name: string; displayName: string };
  challenge: string;
  pubKeyCredParams: Array<{ alg: number; type: PublicKeyCredentialType }>;
  timeout?: number;
  excludeCredentials?: PublicKeyCredentialDescriptorJSON[];
  authenticatorSelection?: AuthenticatorSelectionCriteria;
  attestation?: AttestationConveyancePreference;
  extensions?: AuthenticationExtensionsClientInputs;
}

export interface PasskeyRequestOptionsJSON {
  challenge: string;
  timeout?: number;
  rpId?: string;
  allowCredentials?: PublicKeyCredentialDescriptorJSON[];
  userVerification?: UserVerificationRequirement;
  extensions?: AuthenticationExtensionsClientInputs;
}

export interface PasskeyRegistrationBeginResponse {
  ceremony_id: string;
  options: { publicKey: PasskeyCreationOptionsJSON };
}

export interface PasskeyLoginBeginResponse {
  ceremony_id: string;
  options: { publicKey: PasskeyRequestOptionsJSON };
}

export interface PasskeyRegistrationCredentialJSON {
  id: string;
  rawId: string;
  type: string;
  authenticatorAttachment?: string;
  clientExtensionResults: AuthenticationExtensionsClientOutputs;
  response: {
    clientDataJSON: string;
    attestationObject: string;
    transports?: AuthenticatorTransport[];
  };
}

export interface PasskeyAssertionCredentialJSON {
  id: string;
  rawId: string;
  type: string;
  authenticatorAttachment?: string;
  clientExtensionResults: AuthenticationExtensionsClientOutputs;
  response: {
    clientDataJSON: string;
    authenticatorData: string;
    signature: string;
    userHandle?: string;
  };
}

export function passkeysSupported(): boolean {
  return (
    typeof window !== "undefined" &&
    window.isSecureContext &&
    typeof window.PublicKeyCredential !== "undefined" &&
    typeof navigator.credentials?.create === "function" &&
    typeof navigator.credentials?.get === "function"
  );
}

function base64urlToBuffer(value: string): ArrayBuffer {
  const base64 = value.replace(/-/g, "+").replace(/_/g, "/");
  const padded = base64.padEnd(base64.length + ((4 - (base64.length % 4)) % 4), "=");
  let binary: string;
  try {
    binary = atob(padded);
  } catch {
    throw new Error("服务器返回的通行密钥参数无法解码");
  }
  const bytes = new Uint8Array(binary.length);
  for (let index = 0; index < binary.length; index += 1) {
    bytes[index] = binary.charCodeAt(index);
  }
  return bytes.buffer;
}

function bufferToBase64url(value: ArrayBuffer | ArrayBufferView): string {
  const bytes =
    value instanceof ArrayBuffer
      ? new Uint8Array(value)
      : new Uint8Array(value.buffer, value.byteOffset, value.byteLength);
  let binary = "";
  const chunkSize = 0x8000;
  for (let offset = 0; offset < bytes.length; offset += chunkSize) {
    binary += String.fromCharCode(...bytes.subarray(offset, offset + chunkSize));
  }
  return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

function descriptorToWebAuthn(descriptor: PublicKeyCredentialDescriptorJSON): PublicKeyCredentialDescriptor {
  return {
    id: base64urlToBuffer(descriptor.id),
    type: descriptor.type,
    ...(descriptor.transports ? { transports: descriptor.transports } : {}),
  };
}

export async function createPasskeyCredential(
  options: PasskeyCreationOptionsJSON,
): Promise<PasskeyRegistrationCredentialJSON> {
  const publicKey: PublicKeyCredentialCreationOptions = {
    rp: options.rp,
    user: {
      id: base64urlToBuffer(options.user.id),
      name: options.user.name,
      displayName: options.user.displayName,
    },
    challenge: base64urlToBuffer(options.challenge),
    pubKeyCredParams: options.pubKeyCredParams as PublicKeyCredentialParameters[],
    timeout: options.timeout,
    excludeCredentials: options.excludeCredentials?.map(descriptorToWebAuthn),
    authenticatorSelection: options.authenticatorSelection,
    attestation: options.attestation,
    extensions: options.extensions,
  };
  const credential = (await navigator.credentials.create({ publicKey })) as PublicKeyCredential | null;
  if (!credential) throw new Error("浏览器没有返回通行密钥");
  const response = credential.response as AuthenticatorAttestationResponse;
  const rawId = bufferToBase64url(credential.rawId);
  return {
    id: rawId,
    rawId,
    type: credential.type,
    ...(credential.authenticatorAttachment
      ? { authenticatorAttachment: credential.authenticatorAttachment }
      : {}),
    clientExtensionResults: credential.getClientExtensionResults(),
    response: {
      clientDataJSON: bufferToBase64url(response.clientDataJSON),
      attestationObject: bufferToBase64url(response.attestationObject),
      ...(typeof response.getTransports === "function"
        ? { transports: response.getTransports() as AuthenticatorTransport[] }
        : {}),
    },
  };
}

export async function getPasskeyCredential(
  options: PasskeyRequestOptionsJSON,
): Promise<PasskeyAssertionCredentialJSON> {
  const publicKey: PublicKeyCredentialRequestOptions = {
    challenge: base64urlToBuffer(options.challenge),
    timeout: options.timeout,
    rpId: options.rpId,
    allowCredentials: options.allowCredentials?.map(descriptorToWebAuthn),
    userVerification: options.userVerification,
    extensions: options.extensions,
  };
  const credential = (await navigator.credentials.get({ publicKey })) as PublicKeyCredential | null;
  if (!credential) throw new Error("浏览器没有返回通行密钥");
  const response = credential.response as AuthenticatorAssertionResponse;
  const rawId = bufferToBase64url(credential.rawId);
  return {
    id: rawId,
    rawId,
    type: credential.type,
    ...(credential.authenticatorAttachment
      ? { authenticatorAttachment: credential.authenticatorAttachment }
      : {}),
    clientExtensionResults: credential.getClientExtensionResults(),
    response: {
      clientDataJSON: bufferToBase64url(response.clientDataJSON),
      authenticatorData: bufferToBase64url(response.authenticatorData),
      signature: bufferToBase64url(response.signature),
      ...(response.userHandle ? { userHandle: bufferToBase64url(response.userHandle) } : {}),
    },
  };
}

export interface PasskeyOperationError {
  cancelled: boolean;
  message: string;
}

export function describePasskeyError(error: unknown): PasskeyOperationError {
  if (error instanceof DOMException) {
    switch (error.name) {
      case "NotAllowedError":
        return { cancelled: true, message: "已取消通行密钥操作，或认证器等待超时" };
      case "AbortError":
        return { cancelled: true, message: "已取消通行密钥操作" };
      case "InvalidStateError":
        return { cancelled: false, message: "这个认证器上已经存在相同的通行密钥" };
      case "SecurityError":
        return { cancelled: false, message: "当前页面不允许使用通行密钥，请确认通过固定的 HTTPS 域名访问" };
      case "NotSupportedError":
        return { cancelled: false, message: "当前设备或浏览器不支持所需的通行密钥能力" };
      case "ConstraintError":
        return { cancelled: false, message: "认证器无法创建该通行密钥，请更换认证器后重试" };
      default:
        return { cancelled: false, message: "调用设备认证器失败，请重试" };
    }
  }
  if (error instanceof Error) {
    return { cancelled: false, message: error.message || "调用设备认证器失败，请重试" };
  }
  return { cancelled: false, message: "调用设备认证器失败，请重试" };
}
