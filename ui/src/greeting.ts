import { useSyncExternalStore } from "react";

// The greeting follows the time of day, so a screen left open has to notice the hour change.
function subscribeClock(onTick: () => void): () => void {
  const timer = window.setInterval(onTick, 60_000);
  return () => window.clearInterval(timer);
}

const currentHour = () => new Date().getHours();

export type Greeting = { title: string; highlight?: string };

export function greetingFor(hour: number): Greeting {
  if (hour >= 23 || hour < 5) return { title: "Night shift, Jammy reporting.", highlight: "Jammy" };
  if (hour < 12) return { title: "Good morning, what's next?", highlight: "next" };
  if (hour < 18) return { title: "What are we building?", highlight: "building" };
  return { title: "Evening — let's finish up.", highlight: "finish" };
}

export function useGreeting(): Greeting {
  return greetingFor(useSyncExternalStore(subscribeClock, currentHour));
}
