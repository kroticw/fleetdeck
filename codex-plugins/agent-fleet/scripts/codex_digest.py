#!/usr/bin/env python3
"""Bounded Codex conversation extraction. Original rollouts are never modified."""
import argparse
from collections import deque
import json
import os
from pathlib import Path
import re
import sys
from urllib.parse import urlsplit


def redact(text):
    """Best-effort common-secret redaction, not a publication safety guarantee."""
    text = re.sub(r'-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|\Z)',
                  '[REDACTED PRIVATE KEY]', text, flags=re.S)
    lines = []
    for line in text.splitlines():
        credential_word = re.search(r'(?i)authorization|token|password|passwd|secret|api[_-]?key|private[_-]?key', line)
        if (credential_word and (':' in line or '=' in line)) or re.search(r'(?i)\bbearer\s+', line):
            lines.append('[REDACTED CREDENTIAL LINE]')
        else:
            def auth_url(match):
                try:
                    url = urlsplit(match.group())
                    return '[REDACTED AUTH URL]' if url.username or url.password else match.group()
                except ValueError:
                    return '[REDACTED INVALID URL]'
            line = re.sub(r'https?://\S+', auth_url, line)
            lines.append(line)
    return '\n'.join(lines)


def record_lines(stream, snapshot_bytes, max_record_bytes, coverage):
    """Drain oversized lines in bounded chunks, stopping at the initial size."""
    remaining = snapshot_bytes
    while remaining > 0:
        raw = stream.readline(min(max_record_bytes + 1, remaining))
        if not raw:
            break
        remaining -= len(raw)
        coverage['bytes_read'] += len(raw)
        coverage['lines_read'] += 1
        oversized = len(raw) > max_record_bytes
        ended = raw.endswith(b'\n')
        if oversized:
            while not ended and remaining > 0:
                chunk = stream.readline(min(max_record_bytes + 1, remaining))
                if not chunk:
                    break
                remaining -= len(chunk)
                coverage['bytes_read'] += len(chunk)
                ended = chunk.endswith(b'\n')
            coverage['oversized'] += 1
            continue
        if not ended:
            coverage['unterminated_lines'] += 1
        yield coverage['lines_read'], raw
    coverage['snapshot_complete'] = remaining == 0


def candidate(record, coverage, include_commentary):
    payload = record.get('payload')
    if not isinstance(payload, dict):
        return None
    source = record.get('type')
    kinds = None
    if source == 'response_item' and payload.get('type') == 'message':
        item = payload
        role = item.get('role')
        metadata = item.get('internal_chat_message_metadata_passthrough', {})
        if role == 'user' and isinstance(metadata, dict):
            kinds = metadata.get('content_item_kinds')
            if kinds and (not isinstance(kinds, list) or 'user.text' not in kinds):
                coverage['injected_context'] += 1
                return None
        block_types = {'input_text'} if role == 'user' else {'output_text'}
    elif source == 'event_msg' and payload.get('type') == 'item_completed':
        item = payload.get('item')
        if not isinstance(item, dict):
            return None
        kind = item.get('type')
        role = {'UserMessage': 'user', 'AgentMessage': 'assistant'}.get(kind) if isinstance(kind, str) else None
        block_types = {'text'} if role == 'user' else {'Text'}
    else:
        return None
    if not isinstance(role, str) or role not in {'user', 'assistant'}:
        return None
    phase = item.get('phase') or item.get('channel')
    if role == 'assistant':
        if phase == 'commentary' and not include_commentary:
            coverage['commentary_excluded'] += 1
            return None
        if not isinstance(phase, str) or phase not in {'final_answer', 'final', 'commentary'}:
            coverage['unknown_assistant_phase'] += 1
            return None
    blocks = item.get('content', [])
    if not isinstance(blocks, list):
        return None
    if role == 'user' and kinds and not all(kind == 'user.text' for kind in kinds):
        if len(kinds) != len(blocks):
            coverage['injected_context'] += 1
            return None
        blocks = [block for block, kind in zip(blocks, kinds) if kind == 'user.text']
        coverage['injected_context'] += 1
    texts = [b['text'] for b in blocks if isinstance(b, dict)
             and isinstance(b.get('type'), str) and b['type'] in block_types and isinstance(b.get('text'), str)]
    text = '\n'.join(texts).strip()
    if role == 'user' and not kinds and text.startswith(('<environment_context>', '# AGENTS.md instructions', '<INSTRUCTIONS>')):
        coverage['injected_context'] += 1
        return None
    questions = []
    for q in item.get('questions', []) if isinstance(item.get('questions', []), list) else []:
        if isinstance(q, dict) and isinstance(q.get('title'), str):
            questions.append(q['title'])
            options = q.get('options', [])
            if isinstance(options, list):
                questions.extend('- ' + option for option in options if isinstance(option, str))
    if not text and not questions:
        return None
    return {'role': role, 'text': text, 'questions': '\n'.join(questions),
            'phase': phase, 'source': source, 'id': item.get('id')}


def build_digest(stream, *, snapshot_bytes=None, max_messages=100, max_message_chars=4000,
                 max_total_chars=40000, max_record_bytes=1048576, include_commentary=False):
    for value in [max_messages, max_message_chars, max_total_chars, max_record_bytes]:
        if not isinstance(value, int) or value <= 0:
            raise ValueError('Limits must be positive integers')
    if snapshot_bytes is None:
        start = stream.tell()
        stream.seek(0, os.SEEK_END)
        snapshot_bytes = stream.tell() - start
        stream.seek(start)
    if snapshot_bytes < 0:
        raise ValueError('Snapshot size cannot be negative')
    coverage = dict(snapshot_bytes=snapshot_bytes, bytes_read=0, lines_read=0, malformed=0,
                    oversized=0, unterminated_lines=0, ignored_records=0, duplicates=0,
                    compactions=0, compaction_lines=[], injected_context=0,
                    unknown_assistant_phase=0, commentary_excluded=0, selected_messages=0,
                    omitted_messages=0, truncated_messages=0, snapshot_complete=False)
    messages = deque(maxlen=max_messages)
    recent = deque(maxlen=32)
    turn = None
    for line, raw in record_lines(stream, snapshot_bytes, max_record_bytes, coverage):
        try:
            record = json.loads(raw)
        except (ValueError, UnicodeError, RecursionError):
            coverage['malformed'] += 1
            continue
        if not isinstance(record, dict):
            coverage['ignored_records'] += 1
            continue
        payload = record.get('payload', {})
        if record.get('type') == 'compacted':
            coverage['compactions'] += 1
            # Bound metadata as well as message content.
            if len(coverage['compaction_lines']) < 1000:
                coverage['compaction_lines'].append(line)
            recent.clear()
            continue
        if isinstance(payload, dict) and payload.get('type') == 'task_started':
            turn = payload.get('turn_id', line)
            recent.clear()
        item = candidate(record, coverage, include_commentary)
        if item is None:
            coverage['ignored_records'] += 1
            continue
        # Pair different surfaces once, without globally deduplicating human text.
        normalized = ' '.join(item['text'].split())
        duplicate = None
        for previous in reversed(recent):
            same_id = item['id'] and item['id'] == previous['id']
            nearby_user = item['role'] == 'user' and previous['turn'] == turn and line - previous['line'] <= 5 and normalized == previous['normalized']
            if item['source'] != previous['source'] and item['role'] == previous['role'] and (same_id or nearby_user):
                duplicate = previous
                break
        if duplicate is not None:
            coverage['duplicates'] += 1
            recent.remove(duplicate)
            # Either surface may arrive first or carry only the question.
            merged_text = duplicate['text'] or item['text']
            merged_questions = duplicate['questions'] or item['questions']
            combined = redact('\n'.join(filter(None, [merged_text, merged_questions])))
            duplicate['message']['text'] = combined[:max_message_chars]
            duplicate['message']['truncated'] = len(combined) > max_message_chars
            continue
        text = redact('\n'.join(filter(None, [item['text'], item['questions']])))
        message = {'role': item['role'], 'phase': item['phase'], 'line': line,
                   'text': text[:max_message_chars], 'truncated': len(text) > max_message_chars}
        messages.append(message)
        coverage['selected_messages'] += 1
        recent.append({**item, 'normalized': normalized, 'turn': turn, 'line': line, 'message': message})
    # Keep the freshest conversation when a total budget is reached.
    result = []
    available = max_total_chars
    for message in reversed(messages):
        if available <= 0:
            break
        if len(message['text']) > available:
            message['text'] = message['text'][:available]
            message['truncated'] = True
        available -= len(message['text'])
        result.append(message)
    result.reverse()
    coverage['omitted_messages'] = coverage['selected_messages'] - len(result)
    coverage['truncated_messages'] = sum(m['truncated'] for m in result)
    coverage['selected_line_range'] = [result[0]['line'], result[-1]['line']] if result else []
    return {'format': 'codex-conversation-v1', 'coverage': coverage, 'messages': result,
            'limitations': ['Conversation only; tools, reasoning, subagent messages and replacement histories are excluded.',
                            'Unknown assistant phases are excluded; commentary is opt-in.',
                            'Redaction is best-effort; inspect before any authorized export or publication.']}


def positive(value):
    number = int(value)
    if number <= 0:
        raise argparse.ArgumentTypeError('must be positive')
    return number


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('rollout', type=Path, help='Exact native rollout path; no implicit thread discovery')
    parser.add_argument('--messages', action='store_true', help='Include redacted conversation; default is statistics only')
    parser.add_argument('--include-commentary', action='store_true')
    parser.add_argument('--max-messages', type=positive, default=100)
    parser.add_argument('--max-message-chars', type=positive, default=4000)
    parser.add_argument('--max-total-chars', type=positive, default=40000)
    parser.add_argument('--max-record-bytes', type=positive, default=1048576)
    args = parser.parse_args()
    try:
        with args.rollout.open('rb') as stream:
            size = os.fstat(stream.fileno()).st_size
            result = build_digest(stream, snapshot_bytes=size, max_messages=args.max_messages,
                                  max_message_chars=args.max_message_chars, max_total_chars=args.max_total_chars,
                                  max_record_bytes=args.max_record_bytes, include_commentary=args.include_commentary)
    except (OSError, ValueError) as error:
        print('Cannot read rollout: ' + type(error).__name__, file=sys.stderr)
        return 2
    if not args.messages:
        result.pop('messages')
    print(json.dumps(result, ensure_ascii=False, indent=2))
    return 0


if __name__ == '__main__':
    sys.exit(main())
