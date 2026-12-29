import { useEffect, useRef, useState } from "react";
import { ApiError, synthesizeSpeechResponse } from "./api";
import { Icon } from "./icons";

function preparePlayer(current: HTMLAudioElement | null, onEnded: () => void, onError: () => void): HTMLAudioElement {
  const audio = current ?? new Audio();
  audio.onended = onEnded;
  audio.onerror = onError;
  return audio;
}

export function SpeakButton({ text }: { text: string }) {
  const [state, setState] = useState<"idle" | "loading" | "playing">("idle");
  const [error, setError] = useState("");
  const audioRef = useRef<HTMLAudioElement | null>(null);
  const urlRef = useRef<string | null>(null);
  const cachedTextRef = useRef("");

  useEffect(() => {
    return () => {
      if (audioRef.current) {
        audioRef.current.pause();
        audioRef.current = null;
      }
      if (urlRef.current) {
        URL.revokeObjectURL(urlRef.current);
        urlRef.current = null;
      }
    };
  }, []);

  const stop = () => {
    if (audioRef.current) {
      audioRef.current.pause();
      audioRef.current.currentTime = 0;
    }
    setState("idle");
  };

  const toggle = async () => {
    if (state === "playing") {
      stop();
      return;
    }
    if (state === "loading" || !text.trim()) return;
    setError("");
    try {
      let url = cachedTextRef.current === text ? urlRef.current : null;
      // Reset on every play: a streamed reply swaps in its own onended below.
      const audio = preparePlayer(
        audioRef.current,
        () => setState("idle"),
        () => {
          setState("idle");
          setError("Playback failed");
        },
      );
      audioRef.current = audio;
      if (url) {
        audio.src = url;
        await audio.play();
        setState("playing");
        return;
      }

      setState("loading");
      const res = await synthesizeSpeechResponse(text);
      const canStream =
        typeof MediaSource !== "undefined" &&
        MediaSource.isTypeSupported("audio/mpeg") &&
        res.body !== null;
      if (!canStream) {
        const blob = await res.blob();
        if (urlRef.current) URL.revokeObjectURL(urlRef.current);
        url = URL.createObjectURL(blob);
        urlRef.current = url;
        cachedTextRef.current = text;
        audio.src = url;
        await audio.play();
        setState("playing");
        return;
      }

      const ms = new MediaSource();
      const streamUrl = URL.createObjectURL(ms);
      if (urlRef.current) URL.revokeObjectURL(urlRef.current);
      urlRef.current = streamUrl;
      cachedTextRef.current = "";
      audio.src = streamUrl;
      setState("playing");
      await new Promise<void>((resolve, reject) => {
        ms.addEventListener("sourceopen", () => resolve(), { once: true });
        ms.addEventListener("error", () => reject(new Error("MediaSource error")), { once: true });
      });
      const sb = ms.addSourceBuffer("audio/mpeg");
      const reader = res.body!.getReader();
      const parts: Uint8Array<ArrayBuffer>[] = [];
      let startedPlay = false;
      const waitUpdate = () =>
        new Promise<void>((resolve, reject) => {
          if (!sb.updating) {
            resolve();
            return;
          }
          sb.addEventListener("updateend", () => resolve(), { once: true });
          sb.addEventListener("error", () => reject(new Error("SourceBuffer error")), { once: true });
        });
      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        if (!value || value.byteLength === 0) continue;
        parts.push(new Uint8Array(value));
        await waitUpdate();
        sb.appendBuffer(value);
        if (!startedPlay) {
          startedPlay = true;
          void audio.play().catch(() => {});
        }
      }
      await waitUpdate();
      if (ms.readyState === "open") ms.endOfStream();
      if (parts.length > 0) {
        const cachedBlob = new Blob(parts, { type: "audio/mpeg" });
        const replayUrl = URL.createObjectURL(cachedBlob);
        audio.onended = () => {
          setState("idle");
          if (urlRef.current === streamUrl) {
            urlRef.current = replayUrl;
            cachedTextRef.current = text;
            URL.revokeObjectURL(streamUrl);
          } else {
            URL.revokeObjectURL(replayUrl);
          }
        };
      }
    } catch (err) {
      setState("idle");
      setError(err instanceof ApiError ? err.message : "Could not synthesize speech");
    }
  };

  return (
    <>
      <button
        type="button"
        className="inline-flex items-center gap-1"
        aria-label={state === "playing" ? "Stop audio" : "Listen to reply"}
        title={error || (state === "playing" ? "Stop" : "Listen")}
        disabled={state === "loading"}
        onClick={() => void toggle()}
      >
        <Icon name={state === "playing" ? "stop" : "play"} size={12} />
        {state === "loading" ? "Loading…" : state === "playing" ? "Stop" : "Listen"}
      </button>
      {error && <span className="text-[11px] text-err">{error}</span>}
    </>
  );
}
