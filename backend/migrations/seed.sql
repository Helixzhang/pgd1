-- Demo data. Idempotent, so it is safe to apply on every start.
--
-- The roster is the one the mini-program catalog describes: ids, names, firms
-- and titles match src/mock/lawyers.ts and src/mock/firms.ts in the app, which
-- renders presentation metadata (rating, fee, intro) by id while the server owns
-- who exists, which slots are free, and who holds them. Keep both sides in step.
INSERT INTO lawyers (id,name,firm_id,title,enabled,sort_order) VALUES
  ('L1001','陈立衡','f1','主任 · 一级律师',1,1),
  ('L1002','林婉清','f2','合伙人',1,2),
  ('L1003','黄志远','f1','专职律师',1,3),
  ('L1004','周慕辰','f3','合伙人',1,4),
  ('L1005','苏亦宁','f4','专职律师',1,5),
  ('L1006','何星野','f5','合伙人',1,6),
  ('L1007','邓舒雅','f2','专职律师',1,7),
  ('L1008','罗启川','f6','主任 · 一级律师',1,8),
  ('L1009','郑清和','f3','专职律师',1,9),
  ('L1010','吴明骏','f6','专职律师',1,10),
  ('L1011','曾雅琪','f4','合伙人',1,11),
  ('L1012','彭亦然','f5','专职律师',1,12)
ON CONFLICT (id) DO NOTHING;

-- Retire the three rows the first demo shipped with: the app has no catalog
-- entry for them. Appointments that point at them keep their foreign keys.
UPDATE lawyers SET enabled = 0 WHERE id IN ('L1','L2','L3');
