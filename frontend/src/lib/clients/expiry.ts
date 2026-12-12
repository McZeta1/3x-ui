import dayjs from 'dayjs';

// Calendar month, not 30 days: dayjs clamps Jan 31 to the last day of February.
export function oneMonthFrom(now: Date | number = Date.now()): number {
  return dayjs(now).add(1, 'month').valueOf();
}
