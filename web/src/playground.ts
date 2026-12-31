export interface PlaygroundUsage {
  prompt_tokens?: number;
  completion_tokens?: number;
  total_tokens?: number;
  cached_tokens?: number;
  cache_write_tokens?: number;
}

export interface PlaygroundMessage {
  id: string;
  role: "user" | "assistant";
  content: string;
  reasoning?: string;
  error?: string;
  model?: string;
  usage?: PlaygroundUsage;
  durationMs?: number;
  createdAt: number;
}

export interface PlaygroundConversation {
  id: string;
  title: string;
  messages: PlaygroundMessage[];
  createdAt: number;
  updatedAt: number;
}

export interface PlaygroundSettings {
  model: string;
  imageModel: string;
  keyId: number;
  systemPrompt: string;
  temperature: number | null;
}

export interface GeneratedImage {
  dataUrl?: string;
  url?: string;
}

export interface ImageGenerationResponse {
  images: GeneratedImage[];
  usage?: PlaygroundUsage;
}

export interface ImageGenerationOptions {
  key: string;
  model: string;
  prompt: string;
  signal: AbortSignal;
}

export interface PlaygroundState {
  conversations: PlaygroundConversation[];
  activeId: string | null;
  settings: PlaygroundSettings;
}

export interface ApiMessage {
  role: "system" | "user" | "assistant";
  content: string;
}

export interface StreamChatOptions {
  key: string;
  model: string;
  messages: ApiMessage[];
  temperature: number | null;
  signal: AbortSignal;
  onContent: (delta: string) => void;
  onReasoning: (delta: string) => void;
  onUsage: (usage: PlaygroundUsage) => void;
}

const STORAGE_KEY = "llm-gateway.playground.v1";
const MAX_CONVERSATIONS = 40;

export function createId(): string {
  if (typeof crypto !== "undefined" && "randomUUID" in crypto) return crypto.randomUUID();
  return `${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
}

export function defaultSettings(): PlaygroundSettings {
  return { model: "", imageModel: "", keyId: 0, systemPrompt: "", temperature: null };
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function finiteNumber(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value) ? value : undefined;
}

function sanitizeUsage(raw: unknown): PlaygroundUsage | undefined {
  if (!isRecord(raw)) return undefined;
  const usage: PlaygroundUsage = {};
  const prompt = finiteNumber(raw.prompt_tokens);
  const completion = finiteNumber(raw.completion_tokens);
  const total = finiteNumber(raw.total_tokens);
  const cached = finiteNumber(raw.cached_tokens);
  const cacheWrite = finiteNumber(raw.cache_write_tokens);
  if (prompt !== undefined) usage.prompt_tokens = prompt;
  if (completion !== undefined) usage.completion_tokens = completion;
  if (total !== undefined) usage.total_tokens = total;
  if (cached !== undefined) usage.cached_tokens = cached;
  if (cacheWrite !== undefined) usage.cache_write_tokens = cacheWrite;
  return Object.keys(usage).length > 0 ? usage : undefined;
}

function sanitizeMessage(raw: unknown): PlaygroundMessage | null {
  if (!isRecord(raw)) return null;
  if (raw.role !== "user" && raw.role !== "assistant") return null;
  const createdAt = finiteNumber(raw.created_at) ?? finiteNumber(raw.createdAt) ?? Date.now();
  const message: PlaygroundMessage = {
    id: typeof raw.id === "string" && raw.id ? raw.id : createId(),
    role: raw.role,
    content: typeof raw.content === "string" ? raw.content : "",
    createdAt,
  };
  if (typeof raw.reasoning === "string" && raw.reasoning) message.reasoning = raw.reasoning;
  if (typeof raw.error === "string" && raw.error) message.error = raw.error;
  if (typeof raw.model === "string" && raw.model) message.model = raw.model;
  if (typeof raw.durationMs === "number" && Number.isFinite(raw.durationMs)) message.durationMs = raw.durationMs;
  const usage = sanitizeUsage(raw.usage);
  if (usage) message.usage = usage;
  return message;
}

function sanitizeConversation(raw: unknown): PlaygroundConversation | null {
  if (!isRecord(raw)) return null;
  if (!Array.isArray(raw.messages)) return null;
  const messages: PlaygroundMessage[] = [];
  for (const item of raw.messages) {
    const message = sanitizeMessage(item);
    if (message) messages.push(message);
  }
  if (messages.length === 0) return null;
  const createdAt = finiteNumber(raw.createdAt) ?? Date.now();
  const updatedAt = finiteNumber(raw.updatedAt) ?? createdAt;
  const firstUser = messages.find((message) => message.role === "user");
  const title = typeof raw.title === "string" && raw.title.trim() ? raw.title.trim() : firstUser ? firstUser.content.slice(0, 30) : "对话";
  return {
    id: typeof raw.id === "string" && raw.id ? raw.id : createId(),
    title,
    messages,
    createdAt,
    updatedAt,
  };
}

function sanitizeSettings(raw: unknown): PlaygroundSettings {
  const settings = defaultSettings();
  if (!isRecord(raw)) return settings;
  if (typeof raw.model === "string") settings.model = raw.model;
  if (typeof raw.imageModel === "string") settings.imageModel = raw.imageModel;
  if (typeof raw.keyId === "number" && Number.isFinite(raw.keyId)) settings.keyId = raw.keyId;
  if (typeof raw.systemPrompt === "string") settings.systemPrompt = raw.systemPrompt;
  const temperature = finiteNumber(raw.temperature);
  if (temperature !== null && temperature !== undefined) {
    settings.temperature = Math.min(2, Math.max(0, temperature));
  }
  return settings;
}

export function loadPlaygroundState(): PlaygroundState {
  const fallback: PlaygroundState = { conversations: [], activeId: null, settings: defaultSettings() };
  if (typeof window === "undefined") return fallback;
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (!raw) return fallback;
    const parsed: unknown = JSON.parse(raw);
    if (!isRecord(parsed)) return fallback;
    const conversations: PlaygroundConversation[] = [];
    if (Array.isArray(parsed.conversations)) {
      for (const item of parsed.conversations) {
        if (conversations.length >= MAX_CONVERSATIONS) break;
        const conversation = sanitizeConversation(item);
        if (conversation) conversations.push(conversation);
      }
    }
    conversations.sort((a, b) => b.updatedAt - a.updatedAt);
    const activeId =
      typeof parsed.activeId === "string" && conversations.some((conversation) => conversation.id === parsed.activeId)
        ? parsed.activeId
        : null;
    return { conversations, activeId, settings: sanitizeSettings(parsed.settings) };
  } catch {
    return fallback;
  }
}

export function savePlaygroundState(state: PlaygroundState): void {
  if (typeof window === "undefined") return;
  let conversations = state.conversations.slice(0, MAX_CONVERSATIONS);
  for (let attempt = 0; attempt < 4; attempt += 1) {
    try {
      window.localStorage.setItem(STORAGE_KEY, JSON.stringify({ ...state, conversations }));
      return;
    } catch {
      if (conversations.length <= 1) return;
      conversations = conversations.slice(0, Math.max(1, Math.floor(conversations.length / 2)));
    }
  }
}

function extractText(value: unknown): string {
  if (typeof value === "string") return value;
  if (Array.isArray(value)) {
    let text = "";
    for (const part of value) {
      if (typeof part === "string") text += part;
      else if (isRecord(part) && typeof part.text === "string") text += part.text;
    }
    return text;
  }
  return "";
}

function parseUsage(raw: Record<string, unknown>): PlaygroundUsage {
  const promptDetails = isRecord(raw.prompt_tokens_details) ? raw.prompt_tokens_details : undefined;
  const inputDetails = isRecord(raw.input_tokens_details) ? raw.input_tokens_details : undefined;
  const cached =
    finiteNumber(promptDetails?.cached_tokens) ??
    finiteNumber(inputDetails?.cached_tokens) ??
    finiteNumber(raw.prompt_cache_hit_tokens) ??
    finiteNumber(raw.cache_read_input_tokens);
  const cacheWrite =
    finiteNumber(promptDetails?.cache_write_tokens) ??
    finiteNumber(inputDetails?.cache_write_tokens) ??
    finiteNumber(raw.prompt_cache_write_tokens) ??
    finiteNumber(raw.cache_write_tokens) ??
    finiteNumber(raw.cache_creation_input_tokens);
  const usage: PlaygroundUsage = {};
  const prompt = finiteNumber(raw.prompt_tokens);
  const completion = finiteNumber(raw.completion_tokens);
  const total = finiteNumber(raw.total_tokens);
  if (prompt !== undefined) usage.prompt_tokens = prompt;
  if (completion !== undefined) usage.completion_tokens = completion;
  if (total !== undefined) usage.total_tokens = total;
  if (cached !== undefined) usage.cached_tokens = cached;
  if (cacheWrite !== undefined) usage.cache_write_tokens = cacheWrite;
  return usage;
}

function extractHttpError(text: string, status: number): string {
  try {
    const parsed: unknown = JSON.parse(text);
    if (isRecord(parsed) && isRecord(parsed.error)) {
      const message = parsed.error.message;
      if (typeof message === "string" && message.trim()) return message;
      const code = parsed.error.code;
      if (typeof code === "string" && code.trim()) return code;
    }
  } catch {
    // Fall through to the generic HTTP message.
  }
  return `请求失败（HTTP ${status}）`;
}

export function isAbortError(error: unknown, signal?: AbortSignal): boolean {
  if (signal?.aborted) return true;
  if (typeof DOMException !== "undefined" && error instanceof DOMException) return error.name === "AbortError";
  return error instanceof Error && error.name === "AbortError";
}

/**
 * Calls the gateway's OpenAI-compatible chat endpoint with SSE streaming.
 * The gateway passes SSE frames through unchanged, so this parser accepts the
 * standard `data: {...}` frames plus upstream `error` events.
 */
export async function streamChat(options: StreamChatOptions): Promise<void> {
  const { key, model, messages, temperature, signal, onContent, onReasoning, onUsage } = options;
  const body: Record<string, unknown> = { model, messages, stream: true };
  if (temperature !== null && Number.isFinite(temperature)) body.temperature = temperature;

  let response: Response;
  try {
    response = await fetch("/v1/chat/completions", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Accept: "text/event-stream",
        Authorization: `Bearer ${key}`,
      },
      body: JSON.stringify(body),
      signal,
    });
  } catch (error) {
    if (isAbortError(error, signal)) throw error;
    throw new Error("无法连接网关，请检查网络后重试");
  }

  if (!response.ok) {
    const text = await response.text().catch(() => "");
    throw new Error(extractHttpError(text, response.status));
  }
  if (!response.body) {
    throw new Error("网关没有返回流式响应");
  }

  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";

  const handleLine = (rawLine: string) => {
    const line = rawLine.replace(/\r$/, "");
    if (!line || line.startsWith(":")) return;
    if (!line.startsWith("data:")) return;
    const payload = line.slice(5).trim();
    if (!payload) return;
    if (payload === "[DONE]") return;
    let parsed: unknown;
    try {
      parsed = JSON.parse(payload);
    } catch {
      return;
    }
    if (!isRecord(parsed)) return;
    if (isRecord(parsed.error)) {
      const message = typeof parsed.error.message === "string" && parsed.error.message ? parsed.error.message : "上游在流式响应中返回错误";
      throw new Error(message);
    }
    const choices = Array.isArray(parsed.choices) ? parsed.choices : [];
    const choice = isRecord(choices[0]) ? choices[0] : undefined;
    const delta = choice && isRecord(choice.delta) ? choice.delta : undefined;
    if (delta) {
      const content = extractText(delta.content);
      if (content) onContent(content);
      const reasoning = extractText(delta.reasoning_content ?? delta.reasoning);
      if (reasoning) onReasoning(reasoning);
    }
    if (isRecord(parsed.usage)) {
      onUsage(parseUsage(parsed.usage));
    }
  };

  try {
    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      let newlineIndex = buffer.indexOf("\n");
      while (newlineIndex >= 0) {
        const line = buffer.slice(0, newlineIndex);
        buffer = buffer.slice(newlineIndex + 1);
        handleLine(line);
        newlineIndex = buffer.indexOf("\n");
      }
    }
    buffer += decoder.decode();
    if (buffer.trim()) handleLine(buffer);
  } catch (error) {
    if (isAbortError(error, signal)) throw error;
    throw error;
  } finally {
    reader.releaseLock();
  }
}

function guessImageMime(base64: string): string {
  if (base64.startsWith("/9j/")) return "image/jpeg";
  if (base64.startsWith("UklGR")) return "image/webp";
  if (base64.startsWith("R0lGOD")) return "image/gif";
  return "image/png";
}

export function imageProxyUrl(raw: string): string {
  return `/api/playground/image?url=${encodeURIComponent(raw)}`;
}

/**
 * Calls the gateway's OpenAI-compatible image generation endpoint. Responses
 * may embed base64 images (`b64_json`) or point at upstream URLs; URLs are
 * rendered through the admin-authenticated image proxy endpoint.
 */
export async function requestImageGeneration(options: ImageGenerationOptions): Promise<ImageGenerationResponse> {
  const { key, model, prompt, signal } = options;
  let response: Response;
  try {
    response = await fetch("/v1/images/generations", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Accept: "application/json",
        Authorization: `Bearer ${key}`,
      },
      body: JSON.stringify({ model, prompt }),
      signal,
    });
  } catch (error) {
    if (isAbortError(error, signal)) throw error;
    throw new Error("无法连接网关，请检查网络后重试");
  }
  if (!response.ok) {
    const text = await response.text().catch(() => "");
    throw new Error(extractHttpError(text, response.status));
  }
  let payload: unknown;
  try {
    payload = await response.json();
  } catch {
    throw new Error("网关返回了无法解析的响应");
  }
  if (!isRecord(payload)) throw new Error("网关返回了无法解析的响应");
  const data = Array.isArray(payload.data) ? payload.data : [];
  const images: GeneratedImage[] = [];
  for (const item of data) {
    if (!isRecord(item)) continue;
    const b64 = typeof item.b64_json === "string" ? item.b64_json.trim() : "";
    if (b64) {
      const dataUrl = b64.startsWith("data:") ? b64 : `data:${guessImageMime(b64)};base64,${b64}`;
      images.push({ dataUrl });
      continue;
    }
    const url = typeof item.url === "string" ? item.url.trim() : "";
    if (url) images.push({ url });
  }
  if (images.length === 0) throw new Error("上游没有返回图片");
  const usage = isRecord(payload.usage) ? parseUsage(payload.usage) : undefined;
  return { images, usage: usage && Object.keys(usage).length > 0 ? usage : undefined };
}
