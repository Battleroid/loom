// HTTP side of media: the upload (XHR, for progress events) and the cross-board copy. Both are same-origin
// requests with the session cookie, like the ticket fetch in store/provider.ts; the browser adds Origin and
// Sec-Fetch-Site, which is what the server's CSRF check reads. docs/contracts.md, "Media (M4)".

export type MediaKind = "image" | "video" | "audio" | "file";

/** The server's answer to an upload or copy. */
export interface MediaInfo {
  id: string;
  kind: MediaKind;
  mime: string;
  size: number;
  w: number;
  h: number;
  name: string;
  url: string;
  thumb: string;
}

export class MediaError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
  }
}

export const mediaURL = (id: string) => `/m/${encodeURIComponent(id)}`;
export const thumbURL = (id: string) => `/m/${encodeURIComponent(id)}/thumb`;

function errorText(status: number, body: string): string {
  try {
    const j = JSON.parse(body);
    if (j && typeof j.error === "string") return j.error;
  } catch {
    /* not JSON */
  }
  if (status === 0) return "The connection dropped.";
  return `The server answered ${status}.`;
}

function parseInfo(body: string): MediaInfo {
  const j = JSON.parse(body) as MediaInfo;
  if (!j || typeof j.id !== "string" || !j.id) throw new Error("bad media answer");
  return j;
}

export interface Upload {
  done: Promise<MediaInfo>;
  abort(): void;
}

/** Uploads one file to a board. `onProgress` gets 0..1 as the body goes out. */
export function uploadFile(boardId: string, file: Blob & { name?: string }, onProgress?: (f: number) => void): Upload {
  const xhr = new XMLHttpRequest();
  const done = new Promise<MediaInfo>((resolve, reject) => {
    xhr.open("POST", `/api/boards/${encodeURIComponent(boardId)}/media`);
    xhr.setRequestHeader("Accept", "application/json");
    xhr.setRequestHeader("X-Filename", encodeURIComponent(file.name || "file"));
    // The server sniffs the type itself; send something neutral rather than the browser's guess.
    xhr.setRequestHeader("Content-Type", "application/octet-stream");
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable && e.total > 0) onProgress?.(e.loaded / e.total);
    };
    xhr.onload = () => {
      if (xhr.status === 201) {
        try {
          resolve(parseInfo(xhr.responseText));
        } catch {
          reject(new MediaError("The server's answer made no sense.", xhr.status));
        }
      } else reject(new MediaError(errorText(xhr.status, xhr.responseText), xhr.status));
    };
    xhr.onerror = () => reject(new MediaError("The connection dropped.", 0));
    xhr.onabort = () => reject(new MediaError("Cancelled.", 0));
    xhr.send(file);
  });
  return { done, abort: () => xhr.abort() };
}

/** Copies a media row to another board (cross-board paste). */
export async function copyMedia(mediaId: string, toBoard: string, f: typeof fetch = fetch): Promise<MediaInfo> {
  const res = await f(`/api/media/${encodeURIComponent(mediaId)}/copy?to=${encodeURIComponent(toBoard)}`, {
    method: "POST",
    credentials: "same-origin",
    headers: { Accept: "application/json" },
  });
  const body = await res.text();
  if (res.status !== 201) throw new MediaError(errorText(res.status, body), res.status);
  return parseInfo(body);
}
