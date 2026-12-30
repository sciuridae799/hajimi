//! Platform-neutral reply post-processing utilities shared across IM channels
//! QQ: `[[noreply]]` detection, `[[split]]` bubble splitting,
//! UTF-8 safe chunking, and light Markdown cleanup.

/// Returns true when the model explicitly requested a silent no-reply.
pub fn is_noreply_response(raw: &str) -> bool {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return false;
    }
    if trimmed == "[[noreply]]" || trimmed.eq_ignore_ascii_case("[[no_reply]]") {
        return true;
    }
    let stripped =
        trimmed.trim_matches(|c: char| matches!(c, '`' | '"' | '\'' | ' ' | '\n' | '\r' | '\t'));
    stripped == "[[noreply]]" || stripped.eq_ignore_ascii_case("[[no_reply]]")
}

/// Split a multi-bubble reply on `[[split]]` while respecting a maximum bubble count.
pub fn split_bubbles_capped(raw: &str, max_bubbles: usize) -> Vec<String> {
    let cap = max_bubbles.max(1);
    let mut parts: Vec<String> = raw
        .split("[[split]]")
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .map(ToString::to_string)
        .collect();
    if parts.is_empty() {
        return Vec::new();
    }
    if parts.len() > cap {
        let tail = parts.split_off(cap - 1);
        parts.push(tail.join("\n"));
    }
    parts
}

/// Split text into UTF-8 safe chunks no larger than `max_chars` Unicode scalar values,
/// preferring newline boundaries when available.
pub fn split_utf8_chunks(text: &str, max_chars: usize) -> Vec<String> {
    let limit = max_chars.max(1);
    let mut chunks = Vec::new();
    let mut current = String::new();
    let mut current_len = 0usize;

    for line in text.split_inclusive('\n') {
        let line_len = line.chars().count();
        if current_len + line_len <= limit {
            current.push_str(line);
            current_len += line_len;
            continue;
        }
        if !current.is_empty() {
            chunks.push(std::mem::take(&mut current));
            current_len = 0;
        }
        if line_len <= limit {
            current.push_str(line);
            current_len = line_len;
            continue;
        }
        let mut buf = String::new();
        let mut buf_len = 0usize;
        for ch in line.chars() {
            buf.push(ch);
            buf_len += 1;
            if buf_len >= limit {
                chunks.push(std::mem::take(&mut buf));
                buf_len = 0;
            }
        }
        if !buf.is_empty() {
            current = buf;
            current_len = buf_len;
        }
    }
    if !current.is_empty() {
        chunks.push(current);
    }
    chunks
}
