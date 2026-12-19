-- Demo data. Idempotent, so it is safe to apply on every start.
INSERT INTO lawyers (id,name,firm_id,title,enabled,sort_order) VALUES
  ('L1','李律师','F1','执业 12 年 · 合同与劳动争议',1,1),
  ('L2','王律师','F1','执业 8 年 · 婚姻家事',1,2),
  ('L3','赵律师','F2','执业 15 年 · 公司法务',1,3)
ON CONFLICT (id) DO NOTHING;

