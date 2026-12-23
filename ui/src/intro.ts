import { useEffect, useState } from "react";
import { getIntro, type IntroJSON, type Starter } from "./api";
import { useGreeting, type Greeting } from "./greeting";

export type Intro = { title: string; highlight?: string; starters: Starter[] };

export const fallbackStarters: Starter[] = [
  { icon: "💻", title: "Check my system", prompt: "What's using the most disk space in this workspace?" },
  { icon: "😴", title: "Quiet tidy-up", prompt: "Help me pick one small thing to finish tonight, and leave the rest for tomorrow." },
];

export function introFor(custom: IntroJSON | null, greeting: Greeting): Intro {
  const words = custom?.enabled && custom.title ? { title: custom.title, highlight: custom.highlight } : greeting;
  const starters = custom?.enabled && custom.starters?.length ? custom.starters : fallbackStarters;
  return { title: words.title, highlight: words.highlight, starters };
}

// Kept between screens, so going from Home to a new chat does not change the greeting on the way.
let last: IntroJSON | null = null;

/** The greeting and starters shown on Home and on an empty chat. `wanted` asks the server again, as does a new `key`. */
export function useIntro(wanted: boolean, key = ""): Intro {
  const [custom, setCustom] = useState(last);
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

  return introFor(custom, greeting);
}
