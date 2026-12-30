;; Asks clojure.edn what each case gen.go wrote under the directory given
;; as the first argument reads as, and prints one answer a line: "<case> ok
;; <form>\t<form>..." with every form the file holds, encoded as enc says,
;; or "<case> fail <exception>". It runs alike under the clojure command and
;; under babashka (bb oracle.clj <dir>). A tag but #inst and #uuid is read
;; as a tagged literal, as Aero and Integrant read one with their own
;; readers; clojure.edn alone refuses it.
(require '[clojure.edn :as edn] '[clojure.string :as str])

(defn hexs [s]
  (str/join "." (map #(Integer/toHexString (int %)) (str s))))

(defn enc [x]
  (cond
    (nil? x) "nil"
    (true? x) "true"
    (false? x) "false"
    (instance? Long x) (str "L" x)
    (instance? clojure.lang.BigInt x) (str "N" x)
    (instance? java.math.BigInteger x) (str "N" x)
    (instance? Double x) (str "D" (Double/doubleToRawLongBits x))
    (decimal? x) (str "M" (.unscaledValue ^java.math.BigDecimal x) "s" (.scale ^java.math.BigDecimal x))
    (ratio? x) (str "R" x)
    (string? x) (str "S" (hexs x))
    (char? x) (str "C" (Integer/toHexString (int x)))
    (keyword? x) (str "K" (hexs (subs (str x) 1)))
    (symbol? x) (str "Y" (hexs x))
    (inst? x) (str "I" (inst-ms x))
    (uuid? x) (str "U" x)
    (tagged-literal? x) (str "T" (hexs (:tag x)) " " (enc (:form x)))
    (vector? x) (str "[" (str/join " " (map enc x)) "]")
    (seq? x) (str "(" (str/join " " (map enc x)) ")")
    (map? x) (str "{" (str/join " " (sort (map (fn [[k v]] (str (enc k) "=" (enc v))) x))) "}")
    (set? x) (str "#{" (str/join " " (sort (map enc x))) "}")
    :else (str "?" (.getName (class x)))))

(defn forms [s]
  (let [r (java.io.PushbackReader. (java.io.StringReader. s))]
    (loop [acc []]
      (let [x (edn/read {:eof ::eof :default tagged-literal} r)]
        (if (= ::eof x) acc (recur (conj acc x)))))))

(let [dir (first *command-line-args*)
      files (filter #(str/ends-with? (.getName ^java.io.File %) ".edn") (.listFiles (java.io.File. ^String dir)))]
  (doseq [f (sort-by #(Long/parseLong (str/replace (.getName ^java.io.File %) ".edn" "")) files)]
    (let [n (str/replace (.getName ^java.io.File f) ".edn" "")
          out (try (str "ok " (str/join "\t" (map enc (forms (slurp f :encoding "UTF-8")))))
                   (catch Throwable e (str "fail " (.getName (class e)))))]
      (println n out))))
