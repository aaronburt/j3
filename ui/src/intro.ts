import { useEffect, useState } from "react";
import { getIntro, refreshIntro, type IntroJSON, type Suggestion } from "./api";
import { useGreeting, type Greeting } from "./greeting";

export type Intro = { title: string; highlight?: string; suggestions: Suggestion[] };

export const fallbackSuggestions: Suggestion[] = [
  { kind: "idea", title: "Check my system", why: "See what is taking up the space.", prompt: "What's using the most disk space in this workspace?" },
  { kind: "idea", title: "Quiet tidy-up", why: "One small thing, and the rest tomorrow.", prompt: "Help me pick one small thing to finish tonight, and leave the rest for tomorrow." },
];

export function introFor(custom: IntroJSON | null, greeting: Greeting): Intro {
  const words = custom?.enabled && custom.title ? { title: custom.title, highlight: custom.highlight } : greeting;
  const suggestions = custom?.enabled && custom.suggestions?.length ? custom.suggestions : fallbackSuggestions;
  return { title: words.title, highlight: words.highlight, suggestions };
}

// Kept between screens, so going from Home to a new chat does not change the greeting on the way.
let last: IntroJSON | null = null;

export type LiveIntro = Intro & {
  /** Asks for other suggestions. Missing when Jammy is not writing them. */
  more?: () => void;
  thinking: boolean;
  moreError: string;
};

/** The greeting and suggestions shown on Home and on an empty chat. `wanted` asks the server again, as does a new `key`. */
export function useIntro(wanted: boolean, key = ""): LiveIntro {
  const [custom, setCustom] = useState(last);
  const [thinking, setThinking] = useState(false);
  const [moreError, setMoreError] = useState("");
  const greeting = useGreeting();

  useEffect(() => {
    if (!wanted) return;
    let cancel = false;
    getIntro().then(
      (next) => {
        last = next;
        if (!cancel) setCustom(next);
      },
      () => {},
    );
    return () => {
      cancel = true;
    };
  }, [wanted, key]);

  const more = () => {
    if (thinking) return;
    setThinking(true);
    setMoreError("");
    refreshIntro()
      .then(
        (next) => {
          last = next;
          setCustom(next);
        },
        (err: unknown) => setMoreError(err instanceof Error ? err.message : "Could not get other suggestions."),
      )
      .finally(() => setThinking(false));
  };

  return { ...introFor(custom, greeting), more: custom?.enabled ? more : undefined, thinking, moreError };
}
