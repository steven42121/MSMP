import React from 'react';
import { Tag } from 'antd';
import { Link } from 'react-router-dom';

const states = {
  unconfigured: ['未配置计划', 'default'],
  paused: ['计划已暂停', 'default'],
  waiting: ['等待首次定时结果', 'default'],
  running: ['定时检查中', 'processing'],
  overdue: ['计划已逾期', 'red'],
  interrupted: ['定时检查中断', 'red'],
  failed: ['定时检查失败', 'orange'],
  ready: ['定时检查正常', 'green'],
};

export const needsScheduleAttention = (schedule) =>
  ['interrupted', 'overdue', 'failed', 'unconfigured', 'paused'].includes(schedule?.status);

export function backupJobsLink(policy, jobID) {
  const params = new URLSearchParams({ target_type: 'backup', target_id: policy.id });
  if (jobID) params.set('job_id', jobID);
  return `/cron-jobs?${params}`;
}

export default function BackupSchedule({ policy }) {
  const { schedule } = policy;
  const state = states[schedule?.status];
  if (!state) return null;
  const [label, color] = state;
  return <Link to={backupJobsLink(policy, schedule.job_id)} title={schedule.error || schedule.job_name || label}>
    <Tag color={color}>{label}</Tag>
  </Link>;
}
