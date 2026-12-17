import type { Container, Policy, Provider } from "./api";
import { Card, IconButton, Pill, Row, Segmented, cx, inputClass } from "./ui";

export type Flavour = "strawberry" | "blueberry" | "apricot" | "kiwi";

const flavours: { value: Flavour; hue: number }[] = [
  { value: "strawberry", hue: 5 },
  { value: "blueberry", hue: 285 },
  { value: "apricot", hue: 48 },
  { value: "kiwi", hue: 148 },
];

type Props = {
  snap: { providers: Provider[]; fallback: string; policies: Record<string, Policy>; containers: Container[] };
  setPolicy: (tool: string, p: Policy) => void;
  flavour: Flavour;
  setFlavour: (f: Flavour) => void;
  dark: boolean;
  toggleDark: () => void;
  logout: () => void;
};

export function Settings({ snap, setPolicy, flavour, setFlavour, dark, toggleDark, logout }: Props) {
  return (
    <div className="flex min-h-0 flex-1 flex-wrap content-start gap-5 overflow-auto p-4 md:p-6">
      <Card className="flex-1 basis-[360px]">
        <div className="px-4 py-3.5 font-bold">Providers</div>
        {snap.providers.map((p) => (
          <Row key={p.name}>
            <span className="min-w-24 font-semibold">{p.name}</span>
            <span className="hidden flex-1 truncate font-mono text-muted sm:block">{p.key}</span>
            <Pill className={cx("ml-auto bg-line sm:ml-0", p.state === "primary" ? "text-accent" : "text-muted")}>{p.state}</Pill>
          </Row>
        ))}
        <div className="flex flex-col gap-2 border-t border-line px-4 py-3.5">
          <label htmlFor="fb" className="text-[11px] font-bold uppercase tracking-wider text-muted">
            Fallback order
          </label>
          <input id="fb" defaultValue={snap.fallback} className={cx(inputClass, "font-mono")} />
        </div>
      </Card>

      <Card className="flex-1 basis-[360px]">
        <div className="px-4 py-3.5 font-bold">Tool approvals</div>
        {Object.entries(snap.policies).map(([tool, policy]) => (
          <Row key={tool} className="flex-wrap">
            <span className="flex-1 font-mono">{tool}</span>
            <Segmented
              label={`${tool} policy`}
              value={policy}
              onChange={(p) => setPolicy(tool, p)}
              options={[
                { value: "auto", label: "Auto", icon: "auto" },
                { value: "ask", label: "Ask", icon: "ask" },
                { value: "deny", label: "Deny", icon: "deny" },
              ]}
            />
          </Row>
        ))}
      </Card>

      <Card className="flex-1 basis-[360px]">
        <div className="px-4 py-3.5 font-bold">Containers</div>
        {snap.containers.map((c) => (
          <Row key={c.name}>
            <span className="size-2 rounded-full bg-ok" />
            <span className="min-w-32 font-mono font-semibold">{c.name}</span>
            <span className="hidden flex-1 text-[13px] text-muted sm:block">{c.role}</span>
            <span className="ml-auto font-mono text-xs sm:ml-0">{c.mem}</span>
          </Row>
        ))}
      </Card>

      <Card className="flex flex-1 basis-[360px] flex-col gap-2.5 p-4">
        <div className="font-bold">Access</div>
        <div className="text-[13px] text-muted">One user, one token. Session cookie is HttpOnly and SameSite=Strict.</div>
        <label htmlFor="tok" className="text-[11px] font-bold uppercase tracking-wider text-muted">
          Access token
        </label>
        <input id="tok" type="password" readOnly value="••••••••••••••••" className={cx(inputClass, "font-mono")} />
        <div className="text-[11px] font-bold uppercase tracking-wider text-muted">Flavour</div>
        <div role="group" aria-label="Flavour" className="inline-flex self-start overflow-hidden rounded-[10px] border border-line">
          {flavours.map((f) => (
            <button
              key={f.value}
              type="button"
              aria-label={f.value}
              title={f.value}
              aria-pressed={flavour === f.value}
              onClick={() => setFlavour(f.value)}
              className={cx("flex h-10 w-12 items-center justify-center border-0", flavour === f.value ? "bg-soft" : "bg-transparent")}
            >
              <span className="block size-4 rounded-full" style={{ background: `oklch(0.6 0.2 ${f.hue})` }} />
            </button>
          ))}
        </div>
      </Card>

      <Card className="basis-full md:hidden">
        <div className="px-4 py-3.5 font-bold">Account</div>
        <Row>
          <span className="flex-1 font-semibold">Dark mode</span>
          <button
            type="button"
            role="switch"
            aria-checked={dark}
            aria-label="Dark mode"
            onClick={toggleDark}
            className={cx("flex h-7 w-12 rounded-full p-[3px]", dark ? "justify-end bg-accent" : "bg-line")}
          >
            <i className="block size-[22px] rounded-full bg-white" />
          </button>
        </Row>
        <Row>
          <IconButton icon="logout" label="Log out" tone="danger" size={44} wide className="w-full" onClick={logout} />
        </Row>
      </Card>
    </div>
  );
}
