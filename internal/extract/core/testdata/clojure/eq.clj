;; Reads one EDN number a line from the file given as the first argument
;; and prints, for every ordered pair of them, the pair and what Clojure's
;; = and == answer: "<a> <b> <=> <==>".
(require '[clojure.edn :as edn] '[clojure.string :as str])
(let [texts (vec (remove str/blank? (str/split-lines (slurp (first *command-line-args*)))))
      vals (mapv edn/read-string texts)]
  (println "clojure" (clojure-version))
  (doseq [i (range (count texts)) j (range (count texts))]
    (let [a (vals i) b (vals j)]
      (println (texts i) (texts j) (= a b) (== a b)))))
