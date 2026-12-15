"""Conversation extraction fixtures; no real transcripts or credentials."""
import io
import json
import unittest

from codex_digest import build_digest


def message(role, text, **extra):
    return {'type': 'response_item', 'payload': {
        'type': 'message', 'role': role,
        'content': [{'type': 'input_text' if role == 'user' else 'output_text', 'text': text}],
        **extra,
    }}


def event(role, text, **extra):
    return {'type': 'event_msg', 'payload': {'type': 'item_completed', 'item': {
        'type': 'UserMessage' if role == 'user' else 'AgentMessage',
        'content': [{'type': 'text' if role == 'user' else 'Text', 'text': text}],
        **extra,
    }}}


class DigestTest(unittest.TestCase):
    def digest(self, records, **kwargs):
        raw = ''.join(json.dumps(r, ensure_ascii=False) + '\n' for r in records).encode()
        return build_digest(io.BytesIO(raw), **kwargs)

    def test_final_conversation_and_opt_in_commentary(self):
        records = [message('user', 'Привет'), message('assistant', 'Progress', phase='commentary'),
                   message('assistant', 'Готово', phase='final_answer')]
        result = self.digest(records)
        self.assertEqual([m['text'] for m in result['messages']], ['Привет', 'Готово'])
        self.assertEqual(len(self.digest(records, include_commentary=True)['messages']), 3)

    def test_injected_user_context_is_not_human_input(self):
        records = [message('user', 'PRIVATE CONTEXT', internal_chat_message_metadata_passthrough={
            'content_item_kinds': ['agents_md.instructions']}), message('user', 'Actual request',
            internal_chat_message_metadata_passthrough={'content_item_kinds': ['user.text']})]
        self.assertEqual([m['text'] for m in self.digest(records)['messages']], ['Actual request'])

    def test_duplicate_surfaces_but_repeated_turns_preserved(self):
        records = []
        for turn in ['one', 'two']:
            records += [{'type': 'event_msg', 'payload': {'type': 'task_started', 'turn_id': turn}},
                        message('user', 'Again', id='response-' + turn), event('user', 'Again', id='ui-' + turn),
                        message('assistant', 'OK', id=turn, phase='final_answer'),
                        event('assistant', 'OK', id=turn, phase='final_answer')]
        result = self.digest(records)
        self.assertEqual([m['text'] for m in result['messages']], ['Again', 'OK', 'Again', 'OK'])
        self.assertEqual(result['coverage']['duplicates'], 4)

    def test_event_only_question_survives(self):
        result = self.digest([event('assistant', 'Choose', phase='final_answer',
            questions=[{'title': 'Proceed?', 'options': ['Yes', 'Later']}])])
        self.assertIn('Proceed?', result['messages'][0]['text'])
        self.assertIn('Later', result['messages'][0]['text'])

    def test_tools_reasoning_and_subagents_never_enter_output(self):
        records = [{'type': 'response_item', 'payload': {'type': 'function_call_output', 'output': 'SENTINEL'}},
                   {'type': 'event_msg', 'payload': {'type': 'agent_message', 'message': 'SENTINEL'}},
                   message('assistant', 'SENTINEL', channel='analysis'), message('developer', 'SENTINEL'),
                   message('assistant', 'visible', channel='final')]
        self.assertNotIn('SENTINEL', json.dumps(self.digest(records)))

    def test_compaction_does_not_expand_replacement_history(self):
        result = self.digest([message('user', 'Before'), {'type': 'compacted',
            'payload': {'replacement_history': [message('user', 'SENTINEL')], 'message': 'SENTINEL'}},
            message('assistant', 'After', phase='final_answer')])
        self.assertEqual(result['coverage']['compactions'], 1)
        self.assertEqual(result['coverage']['compaction_lines'], [2])
        self.assertNotIn('SENTINEL', json.dumps(result))

    def test_invalid_scalar_and_oversized_records_are_counted(self):
        raw = b'{bad}\n42\n' + b'x' * 200 + b'\n' + json.dumps(message('user', 'ok')).encode() + b'\n'
        result = build_digest(io.BytesIO(raw), max_record_bytes=160)
        self.assertEqual(result['coverage']['malformed'], 1)
        self.assertEqual(result['coverage']['oversized'], 1)
        self.assertEqual(result['coverage']['lines_read'], 4)
        self.assertEqual(result['messages'][0]['text'], 'ok')

    def test_latest_messages_and_unicode_limits(self):
        result = self.digest([message('user', 'старое'), message('user', 'новое сообщение'),
                              message('assistant', 'готово', phase='final_answer')],
                             max_messages=2, max_message_chars=8, max_total_chars=10)
        self.assertEqual(result['messages'][-1]['text'], 'готово')
        self.assertLessEqual(sum(len(m['text']) for m in result['messages']), 10)
        self.assertGreater(result['coverage']['omitted_messages'], 0)
        self.assertGreater(result['coverage']['truncated_messages'], 0)

    def test_snapshot_boundary_excludes_later_appends(self):
        first = (json.dumps(message('user', 'first')) + '\n').encode()
        raw = first + (json.dumps(message('user', 'later')) + '\n').encode()
        result = build_digest(io.BytesIO(raw), snapshot_bytes=len(first))
        self.assertEqual([m['text'] for m in result['messages']], ['first'])
        self.assertEqual(result['coverage']['bytes_read'], len(first))

    def test_obvious_credentials_are_redacted_before_truncation(self):
        text = 'API_TOKEN=fixture-secret\nAuthorization: Bearer fixture-bearer\n-----BEGIN PRIVATE KEY-----\nfixture-key\n-----END PRIVATE KEY-----\nSafe prose'
        result = self.digest([message('user', text)])
        body = result['messages'][0]['text']
        for secret in ['fixture-secret', 'fixture-bearer', 'fixture-key']:
            self.assertNotIn(secret, body)
        self.assertIn('Safe prose', body)

    def test_invalid_limits_rejected(self):
        with self.assertRaises(ValueError):
            self.digest([], max_messages=0)

    def test_unknown_assistant_phase_is_not_assumed_public(self):
        result = self.digest([message('assistant', 'SENTINEL', phase='unknown'),
                              message('assistant', 'SENTINEL')])
        self.assertEqual(result['messages'], [])
        self.assertEqual(result['coverage']['unknown_assistant_phase'], 2)

    def test_malformed_field_types_do_not_crash_or_leak(self):
        records = [message([], 'SENTINEL'), message('assistant', 'SENTINEL', phase={}),
                   event('assistant', 'SENTINEL', type=[]),
                   {'type': 'response_item', 'payload': {'type': 'message', 'role': 'user',
                    'content': [{'type': [], 'text': 'SENTINEL'}]}}]
        self.assertEqual(self.digest(records)['messages'], [])

    def test_paired_event_keeps_question_missing_from_response(self):
        result = self.digest([message('assistant', 'Choose', id='a', phase='final_answer'),
                              event('assistant', 'Choose', id='a', phase='final_answer',
                                    questions=[{'title': 'Which?', 'options': ['A', 'B']}])])
        self.assertEqual(len(result['messages']), 1)
        self.assertIn('Which?', result['messages'][0]['text'])

    def test_multiple_user_text_blocks_and_mixed_context(self):
        item = message('user', 'First')
        item['payload']['content'].append({'type': 'input_text', 'text': 'Second'})
        item['payload']['internal_chat_message_metadata_passthrough'] = {'content_item_kinds': ['user.text', 'user.text']}
        mixed = message('user', 'SENTINEL')
        mixed['payload']['content'].append({'type': 'input_text', 'text': 'Human'})
        mixed['payload']['internal_chat_message_metadata_passthrough'] = {'content_item_kinds': ['agents_md.instructions', 'user.text']}
        result = self.digest([item, mixed])
        self.assertEqual([m['text'] for m in result['messages']], ['First\nSecond', 'Human'])

    def test_question_event_before_response_keeps_explanation(self):
        result = self.digest([event('assistant', '', id='a', phase='final_answer',
                                    questions=[{'title': 'Which?', 'options': ['A', 'B']}]),
                              message('assistant', 'Explanation', id='a', phase='final_answer')])
        self.assertEqual(len(result['messages']), 1)
        self.assertIn('Which?', result['messages'][0]['text'])
        self.assertIn('Explanation', result['messages'][0]['text'])

    def test_human_discussion_of_context_markers_is_preserved(self):
        text = 'Explain how <environment_context> is parsed'
        result = self.digest([message('user', text, internal_chat_message_metadata_passthrough={
            'content_item_kinds': ['user.text']}), message('user', text)])
        self.assertEqual([m['text'] for m in result['messages']], [text, text])


if __name__ == '__main__':
    unittest.main()
