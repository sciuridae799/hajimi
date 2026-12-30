//! Adapted from upstream fe15421, src/channel/qq/mod.rs (see LICENSE).
fn strip_paired_bold_in_line(line: &str) -> String {
    if !line.contains("**") {
        return line.to_string();
    }

    let bytes = line.as_bytes();
    let mut candidates: Vec<(usize, bool, bool)> = Vec::new();
    let mut i = 0usize;
    while i + 1 < bytes.len() {
        if bytes[i] == b'*' && bytes[i + 1] == b'*' {
            let run_start = i;
            while i < bytes.len() && bytes[i] == b'*' {
                i += 1;
            }
            let run_len = i - run_start;
            if run_len != 2 {
                continue;
            }
            if is_inside_url(line, run_start) {
                continue;
            }
            let before = line[..run_start].chars().next_back();
            let after = line[run_start + 2..].chars().next();
            let is_power_op = (before.is_some_and(|c| c.is_ascii_alphanumeric())
                && after.is_some_and(|c| c.is_ascii_alphanumeric()))
                || (before == Some(')') && after.is_some_and(|c| c.is_ascii_digit()));
            if is_power_op {
                continue;
            }
            let can_open = after.is_some_and(|c| !c.is_whitespace());
            let can_close = before.is_some_and(|c| !c.is_whitespace());
            candidates.push((run_start, can_open, can_close));
        } else {
            i += 1;
        }
    }

    let mut strip_offsets: Vec<usize> = Vec::new();
    let mut open_pos: Option<usize> = None;
    for (pos, can_open, can_close) in candidates {
        if let Some(op) = open_pos {
            if can_close && pos > op + 2 {
                strip_offsets.push(op);
                strip_offsets.push(pos);
                open_pos = None;
                continue;
            }
        }
        if open_pos.is_none() && can_open {
            open_pos = Some(pos);
        }
    }

    if strip_offsets.is_empty() {
        return line.to_string();
    }
    strip_offsets.sort_unstable();

    let mut out = String::with_capacity(line.len());
    let mut cursor = 0usize;
    for pos in strip_offsets {
        out.push_str(&line[cursor..pos]);
        cursor = pos + 2;
    }
    out.push_str(&line[cursor..]);
    out
}

/// 转成 QQ 纯文本，保留链接地址、算式和代码块内容。
fn strip_light_markdown(text: &str) -> String {
    use std::sync::LazyLock;
    static INLINE: LazyLock<regex::Regex> = LazyLock::new(|| {
        regex::Regex::new(r"!?\[([^\[\]]*)\]\((https?://[^\s()]+)\)|`([^`]+)`|(https?://\S+)|__([^_\s][^_]*?)__|~~([^~\s][^~]*?)~~").unwrap()
    });
    let mut fence = None;

    let mut kept_lines: Vec<String> = Vec::new();
    for raw_line in text.split('\n') {
        let line = raw_line.strip_suffix('\r').unwrap_or(raw_line);
        let trimmed = line.trim();
        if let Some(marker) = fence {
            if trimmed == marker {
                fence = None;
            } else {
                kept_lines.push(line.to_owned());
            }
            continue;
        }
        if let Some(marker) = ["```", "~~~"].into_iter().find(|m| trimmed.starts_with(m) && !trimmed[3..].contains(m)) {
            fence = Some(marker);
            continue;
        }
        if matches!(trimmed, "---" | "***" | "___") {
            continue;
        }
        let header = line.trim_start_matches('#');
        let line = if (1..=6).contains(&(line.len() - header.len())) && header.starts_with(' ') {
            header.trim_start()
        } else {
            line
        };
        let without_fences = if line.contains("```") {
            line.replace("```", "")
        } else {
            line.to_string()
        };
        let mut clean = INLINE.replace_all(&without_fences, |c: &regex::Captures| {
            if let Some(url) = c.get(2) {
                return format!("{} {}", &c[1], url.as_str()).trim().to_owned();
            }
            if let Some(struck) = c.get(6) {
                return format!("（划去“{}”）", struck.as_str());
            }
            c.iter().skip(3).flatten().next().unwrap().as_str().to_owned()
        }).into_owned();
        clean = strip_paired_bold_in_line(&clean);
        let s = clean.trim();
        if s.starts_with('|') && s.ends_with('|') && s.matches('|').count() >= 3 {
            let cells: Vec<_> = s[1..s.len()-1].split('|').map(str::trim).collect();
            if cells.iter().all(|x| x.contains("---") && x.trim_matches([':', '-']).is_empty()) {
                continue;
            }
            clean = cells.join("  ");
        } else if let Some(item) = s.strip_prefix("- ").or_else(|| s.strip_prefix("* ")).or_else(|| s.strip_prefix("+ ")) {
            clean = format!("· {item}");
        } else if let Some(quote) = s.strip_prefix("> ") {
            clean = format!("「{quote}」");
        }
        kept_lines.push(clean);
    }

    kept_lines.join("\n")
}

fn is_inside_url(s: &str, byte_idx: usize) -> bool {
    let prefix = &s[..byte_idx];
    let token_start = prefix
        .rfind(|c: char| c.is_whitespace() || matches!(c, '（' | '(' | '「' | '《' | '【'))
        .map_or(0, |p| {
            let ch = prefix[p..].chars().next().unwrap();
            p + ch.len_utf8()
        });
    let token = &prefix[token_start..];
    token.starts_with("http://") || token.starts_with("https://")
}

pub fn bubble_pause_ms_with_mode(next_bubble: &str, short_mode: bool) -> u64 {
    let chars = next_bubble.chars().count() as u64;
    if short_mode {
        320 + (chars.saturating_mul(14)).min(680)
    } else {
        450 + (chars.saturating_mul(18)).min(1150)
    }
}

fn is_noreply_response(text: &str) -> bool {
    let trimmed = text.trim();
    if trimmed.is_empty() {
        return false;
    }
    let lower = trimmed.to_ascii_lowercase();
    if lower == "[[noreply]]" {
        return true;
    }
    if lower.contains("[[noreply]]") {
        let stripped = lower.replace("[[noreply]]", "");
        return stripped
            .chars()
            .all(|c| c.is_whitespace() || matches!(c, '。' | '.' | '!' | '！' | '`' | '"' | '\''));
    }
    false
}

/// Remove standalone `[[noreply]]` lines that may leak at the end of a real reply
/// (e.g. if a background task notification woke the planner after the real answer).
fn strip_stray_noreply_lines(text: &str) -> String {
    let kept: Vec<&str> = text
        .lines()
        .filter(|line| !is_noreply_response(line))
        .collect();
    kept.join("\n").trim().to_string()
}

fn strip_xml_thought_blocks(text: &str) -> (String, bool) {
    let mut cur = text.to_string();
    let mut changed = false;
    for tag in ["thought", "thinking", "internal_monologue"] {
        let open = format!("<{tag}>");
        let close = format!("</{tag}>");
        loop {
            let lower = cur.to_ascii_lowercase();
            let Some(start) = lower.find(&open) else {
                break;
            };
            if let Some(rel_end) = lower[start + open.len()..].find(&close) {
                let end = start + open.len() + rel_end + close.len();
                let mut next = String::with_capacity(cur.len());
                next.push_str(&cur[..start]);
                next.push_str(&cur[end..]);
                cur = next;
                changed = true;
            } else {
                // Unclosed thought tag: if non-empty real text precedes it, drop the leaked tail.
                let prefix = cur[..start].trim();
                if !prefix.is_empty() {
                    cur = prefix.to_string();
                    changed = true;
                }
                break;
            }
        }
    }
    (cur.trim().to_string(), changed)
}

fn is_cot_checklist_line(trimmed_lower: &str) -> bool {
    let is_bullet = trimmed_lower.starts_with("- ") || trimmed_lower.starts_with("* ");
    if !is_bullet {
        return false;
    }
    let body = trimmed_lower[2..].trim();
    const PATTERNS: &[&str] = &[
        "any `。`",
        "any 。",
        "any period",
        "any markdown",
        "any ai clich",
        "any clich",
        "no markdown",
        "no period",
        "no trailing",
        "no clich",
        "no ai clich",
        "triggers? none",
        "none!",
        "clean!",
        "check:",
    ];
    PATTERNS.iter().any(|p| body.contains(p))
}

fn is_cot_strong_line(trimmed_lower: &str) -> bool {
    const DIRECT_PREFIXES: &[&str] = &[
        "check every single word",
        "check every word",
        "catch that clich",
        "let's re-verify",
        "let me re-verify",
        "let's double-check",
        "let me double-check",
        "self-check:",
        "style check:",
        "tone check:",
        "cliché check:",
        "cliche check:",
        "final check:",
        "quick check:",
        "good thing i always scan",
    ];
    if DIRECT_PREFIXES.iter().any(|p| trimmed_lower.starts_with(p)) {
        return true;
    }
    if trimmed_lower.contains("catch that clich")
        || trimmed_lower.contains("check every single word")
        || trimmed_lower.contains("good thing i always scan before outputting")
    {
        return true;
    }
    let wait_prefix = trimmed_lower.starts_with("wait —")
        || trimmed_lower.starts_with("wait –")
        || trimmed_lower.starts_with("wait - ")
        || trimmed_lower.starts_with("wait, stop")
        || trimmed_lower.starts_with("wait! stop")
        || trimmed_lower.starts_with("wait!! ")
        || trimmed_lower.starts_with("wait... ");
    if wait_prefix {
        const WAIT_CUES: &[&str] = &[
            "stop",
            "catch",
            "i just wrote",
            "i wrote",
            "clich",
            "markdown",
            "period",
            "replace ",
            "re-verify",
            "let me fix",
            "let's fix",
            "rewrite",
        ];
        if WAIT_CUES.iter().any(|c| trimmed_lower.contains(c)) {
            return true;
        }
    }
    false
}

fn find_last_cot_handoff_end(tail: &str) -> Option<usize> {
    let lower = tail.to_ascii_lowercase();
    const MARKERS: &[&str] = &[
        "ready!",
        "final reply:",
        "final response:",
        "final version:",
        "final output:",
        "revised reply:",
        "revised version:",
        "send this:",
    ];
    let mut best_end: Option<usize> = None;
    for marker in MARKERS {
        if let Some(pos) = lower.rfind(marker) {
            let line_start = lower[..pos].rfind('\n').map_or(0, |i| i + 1);
            let before_on_line = lower[line_start..pos].trim();
            if before_on_line.is_empty() {
                let end = pos + marker.len();
                if best_end.map_or(true, |cur| end > cur) {
                    best_end = Some(end);
                }
            }
        }
    }
    best_end
}

fn extract_reverify_paragraph(tail: &str) -> Option<String> {
    let lower = tail.to_ascii_lowercase();
    let marker_pos = lower
        .find("let's re-verify:")
        .or_else(|| lower.find("let me re-verify:"))?;
    let after_marker = &tail[marker_pos..];
    let nl = after_marker.find('\n')?;
    let rest = after_marker[nl + 1..].trim_start_matches(['\r', '\n']);
    let mut out_lines = Vec::new();
    for line in rest.lines() {
        let t = line.trim();
        let tl = t.to_ascii_lowercase();
        if t.is_empty() && !out_lines.is_empty() {
            break;
        }
        if is_cot_strong_line(&tl) || is_cot_checklist_line(&tl) || tl.starts_with("ready!") {
            break;
        }
        if !t.is_empty() {
            out_lines.push(line);
        }
    }
    let joined = out_lines.join("\n").trim().to_string();
    if joined.is_empty() {
        None
    } else {
        Some(joined)
    }
}

/// Pre-send guard against mid-stream leaked model chain-of-thought / English self-check blocks
/// (e.g. `Wait — STOP!! CATCH THAT CLICHÉ!! ... Check every single word: ... Ready!<final>`).
/// Requires unmistakable CoT self-audit signatures so normal bilingual/code replies are untouched.
fn strip_leaked_cot(text: &str) -> (String, bool) {
    let (after_xml, xml_changed) = strip_xml_thought_blocks(text);
    if after_xml.is_empty() {
        return (after_xml, xml_changed);
    }

    let mut cot_start_byte: Option<usize> = None;
    let mut strong_hits = 0usize;
    let mut checklist_hits = 0usize;
    let mut unmistakable = false;
    let mut offset = 0usize;

    for raw_line in after_xml.split_inclusive('\n') {
        let trimmed = raw_line.trim();
        let lower = trimmed.to_ascii_lowercase();
        let strong = is_cot_strong_line(&lower);
        let checklist = is_cot_checklist_line(&lower);
        if strong {
            strong_hits += 1;
            if cot_start_byte.is_none() {
                cot_start_byte = Some(offset);
            }
            if lower.contains("catch that clich")
                || lower.contains("check every single word")
                || lower.contains("good thing i always scan")
            {
                unmistakable = true;
            }
        } else if checklist {
            checklist_hits += 1;
            if cot_start_byte.is_none() {
                cot_start_byte = Some(offset);
            }
            if lower.contains("any `。`")
                || lower.contains("any markdown?")
                || lower.contains("any ai clich")
            {
                unmistakable = true;
            }
        }
        offset += raw_line.len();
    }

    let has_cot_leak = unmistakable
        || (strong_hits >= 2)
        || (strong_hits >= 1 && checklist_hits >= 1)
        || checklist_hits >= 2;
    let Some(start_byte) = cot_start_byte.filter(|_| has_cot_leak) else {
        return (after_xml, xml_changed);
    };

    let tail = &after_xml[start_byte..];
    if let Some(handoff_end) = find_last_cot_handoff_end(tail) {
        let after_handoff = tail[handoff_end..].trim();
        if !after_handoff.is_empty() {
            let first_line_low = after_handoff
                .lines()
                .next()
                .unwrap_or("")
                .trim()
                .to_ascii_lowercase();
            if !is_cot_strong_line(&first_line_low) && !is_cot_checklist_line(&first_line_low) {
                return (after_handoff.to_string(), true);
            }
        }
    }

    if let Some(revised) = extract_reverify_paragraph(tail) {
        return (revised, true);
    }

    let before = after_xml[..start_byte].trim();
    if !before.is_empty() {
        return (before.to_string(), true);
    }

    (after_xml, xml_changed)
}

pub fn clean(text: &str) -> String {
    let (body, _) = strip_leaked_cot(text);
    let body = strip_stray_noreply_lines(&body);
    strip_light_markdown(&body)
}

#[cfg(test)]
mod tests {
    #[test]
    fn clean_qq() {
        assert_eq!(
            super::clean("- **见**[文档](https://a.cn/q?a=1)\n| 甲 | 乙 |\n|:---|---:|\n| `a` | `b` |\n~~~py\nx ** 2\n~~~"),
            "· 见文档 https://a.cn/q?a=1\n甲  乙\na  b\nx ** 2"
        );
        assert_eq!(
            super::clean("## **晚安**\n```python\nx = 2 ** 3\n```\n[[noreply]]\n再见"),
            "晚安\nx = 2 ** 3\n再见"
        );
        assert_eq!(
            super::clean("https://example.org/a**b**c"),
            "https://example.org/a**b**c"
        );
    }
}
