import type { Intro } from "./intro";
import { Jar } from "./icons";

type Props = {
  intro: Intro;
  level: "h1" | "h2";
  onStarter: (prompt: string) => void;
};

/** The greeting and starters. Home and an empty chat share it, so it holds still between the two. */
export function Hello({ intro, level: Heading, onStarter }: Props) {
  const { title, highlight, starters } = intro;
  const at = highlight ? title.indexOf(highlight) : -1;
  return (
    <>
      <div className="intro">
        <Jar />
        <Heading>
          {at >= 0 && highlight ? (
            <>
              {title.slice(0, at)}
              <span className="grad-text">{highlight}</span>
              {title.slice(at + highlight.length)}
            </>
          ) : (
            title
          )}
        </Heading>
      </div>
      <div className="starters">
        {starters.map((s) => (
          <button key={s.title} type="button" className="starter" title={s.prompt} onClick={() => onStarter(s.prompt)}>
            {s.title}
          </button>
        ))}
      </div>
    </>
  );
}
