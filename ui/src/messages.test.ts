import { describe, expect, it } from "vitest";
import type { MessageJSON } from "./api";
import { applyToolOutput, matchMentionCommands, matchSlashCommands, parseHosts, secretPlaceholder, outputOk, parseGoalCommand, splitUserMessage, toChatItems, toolArg, toolItem, toolKind, upsertApproval, dropPendingApprovals, type ApprovalItem } from "./messages";

function row(partial: Partial<MessageJSON>): MessageJSON {
  return { id: 0, role: "user", text: "", payload: null, tokens_in: 0, tokens_out: 0, cost_usd: 0, created_at: "", ...partial };
}

describe("toolKind", () => {
  it("maps web tools and defaults to shell", () => {
    expect(toolKind("web_search")).toBe("search");
    expect(toolKind("web_fetch")).toBe("fetch");
    expect(toolKind("file_write")).toBe("shell");
  });
});

describe("toolArg", () => {
  it("picks the field that best describes each tool", () => {
    expect(toolArg("shell_exec", '{"command":"ls -la"}')).toBe("ls -la");
    expect(toolArg("file_read", '{"path":"/workspace/a.txt"}')).toBe("/workspace/a.txt");
    expect(toolArg("web_search", '{"query":"go generics"}')).toBe("go generics");
    expect(toolArg("audio_speak", JSON.stringify({ text: "x".repeat(200) }))).toHaveLength(80);
  });

  it("returns the raw arguments when they are not a JSON object", () => {
    expect(toolArg("shell_exec", "not json")).toBe("not json");
    expect(toolArg("shell_exec", "[1,2]")).toBe("[1,2]");
  });
});

describe("outputOk", () => {
  it("reads the exit marker", () => {
    expect(outputOk("done\n[exit 0]")).toBe(true);
    expect(outputOk("boom\n[exit 2]")).toBe(false);
    expect(outputOk("[exit -1]")).toBe(false);
    expect(outputOk("no marker")).toBeUndefined();
  });
});

describe("applyToolOutput", () => {
  it("splits shell output into lines with a summary", () => {
    const item = applyToolOutput(toolItem("shell_exec", '{"command":"echo hi"}'), "hi\n[exit 0]");
    expect(item.body).toEqual(["hi", "[exit 0]"]);
    expect(item.ok).toBe(true);
    expect(item.summary).toBe("[exit 0]");
  });
});

describe("splitUserMessage", () => {
  it("pulls media notes out of the displayed text", () => {
    const text =
      'Look at this\n<untrusted_media_content source="a&amp;b.png" kind="image">\na cat\n</untrusted_media_content>';
    const { display, notes } = splitUserMessage(text);
    expect(display).toBe("Look at this");
    expect(notes).toEqual([{ source: "a&b.png", kind: "image", text: "a cat" }]);
  });

  it("drops the uploaded-files preamble", () => {
    const { display } = splitUserMessage("Files uploaded to the workspace:\n- /workspace/uploads/a.txt\n\nsummarise it");
    expect(display).toBe("summarise it");
  });
});

describe("toChatItems", () => {
  it("attaches tool results to the call that produced them", () => {
    const items = toChatItems([
      row({ role: "user", text: "run ls" }),
      row({
        role: "assistant",
        text: "",
        payload: { tool_calls: [{ id: "c1", function: { name: "shell_exec", arguments: '{"command":"ls"}' } }] },
      }),
      row({ role: "tool", tool_call_id: "c1", text: "a.txt\n[exit 0]" }),
      row({ role: "assistant", text: "There is one file.", tokens_in: 10, tokens_out: 4 }),
    ]);
    expect(items.map((i) => i.type)).toEqual(["user", "tool", "assistant"]);
    const tool = items[1];
    expect(tool.type === "tool" && tool.ok).toBe(true);
    expect(tool.type === "tool" && tool.body).toEqual(["a.txt", "[exit 0]"]);
  });

  it("exposes attach_file results as attachments", () => {
    const items = toChatItems([
      row({
        role: "assistant",
        text: "",
        payload: { tool_calls: [{ id: "c1", function: { name: "attach_file", arguments: '{"path":"/workspace/c.png"}' } }] },
      }),
      row({ role: "tool", tool_call_id: "c1", text: "attached /workspace/uploads/ab12cd34-c.png (image/png, 120 bytes)" }),
      row({ role: "assistant", text: "Here it is." }),
    ]);
    const tool = items[0];
    expect(tool.type === "tool" && tool.attachments).toEqual([
      { name: "ab12cd34-c.png", path: "/workspace/uploads/ab12cd34-c.png", content_type: "image/png" },
    ]);
  });

  it("ignores tool results with no matching call", () => {
    const items = toChatItems([row({ role: "tool", tool_call_id: "missing", text: "orphan" })]);
    expect(items).toEqual([]);
  });
});

describe("parseGoalCommand", () => {
  it("extracts the task from /goal", () => {
    expect(parseGoalCommand("/goal build a todo app")).toBe("build a todo app");
    expect(parseGoalCommand("  /GOAL x\ny ")).toBe("x\ny");
    expect(parseGoalCommand("/goal")).toBeNull();
    expect(parseGoalCommand("/goals nope")).toBeNull();
    expect(parseGoalCommand("hello /goal x")).toBeNull();
  });
});

describe("matchSlashCommands", () => {
  it("suggests commands for a lone slash word", () => {
    expect(matchSlashCommands("/").map((c) => c.name)).toEqual(["/goal"]);
    expect(matchSlashCommands("/go").map((c) => c.name)).toEqual(["/goal"]);
  });
  it("stays quiet otherwise", () => {
    expect(matchSlashCommands("/goal")).toEqual([]);
    expect(matchSlashCommands("/goal do it")).toEqual([]);
    expect(matchSlashCommands("hello /go")).toEqual([]);
    expect(matchSlashCommands("/x")).toEqual([]);
  });
});

describe("@secret command", () => {
  it("suggests @secret for a lone mention", () => {
    expect(matchMentionCommands("@").map((c) => c.name)).toEqual(["@secret"]);
    expect(matchMentionCommands("@sec").map((c) => c.name)).toEqual(["@secret"]);
    expect(matchMentionCommands("@secret").map((c) => c.name)).toEqual(["@secret"]);
    expect(matchMentionCommands("hi @sec")).toEqual([]);
    expect(matchMentionCommands("@x")).toEqual([]);
  });
  it("parses hosts and builds placeholders", () => {
    expect(parseHosts("API.example.com, *.x.io  api.example.com")).toEqual(["api.example.com", "*.x.io"]);
    expect(secretPlaceholder("KEY")).toBe("{{secret:KEY}}");
  });
});

describe("approvals across a reconnect", () => {
  const card: ApprovalItem = { type: "approval", tool: "memory_append", note: "", diff: "x", state: "pending", toolCallId: "a1" };

  it("shows a replayed request once", () => {
    const items = upsertApproval(upsertApproval([], card), { ...card, diff: "y" });
    expect(items).toEqual([{ ...card, diff: "y" }]);
  });

  it("drops only the requests still pending", () => {
    const answered: ApprovalItem = { ...card, toolCallId: "a0", state: "approved" };
    expect(dropPendingApprovals([answered, card])).toEqual([answered]);
    const unchanged = [answered];
    expect(dropPendingApprovals(unchanged)).toBe(unchanged);
  });
});
