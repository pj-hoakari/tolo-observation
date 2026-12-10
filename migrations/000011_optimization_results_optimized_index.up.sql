CREATE INDEX optimization_results_event_id_optimized_idx
    ON optimization_results (event_id, id DESC)
    WHERE verdict = 'VERDICT_OPTIMIZED';
