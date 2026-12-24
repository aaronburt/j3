import { Jar } from "./icons";
import type { LiveIntro } from "./intro";
import { Suggestions, type SuggestionActions } from "./Suggestions";

type Props = SuggestionActions & {
  intro: LiveIntro;
  level: "h1" | "h2";
};

/** The greeting and suggestions. Home and an empty chat share it, so it holds still between the two. */
export function Hello({ intro, level: Heading, ...actions }: Props) {
  const { title, highlight } = intro;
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
      <Suggestions intro={intro} {...actions} />
    </>
  );
}
