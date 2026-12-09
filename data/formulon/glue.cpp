// The C ABI formulon.wasm exports to engine/engine.go (wasm32-wasip1 reactor, Formulon v0.19.0's C ABI of
// src/c_api/formulon_c.h): fx_alloc and fx_free manage buffers in linear memory; fx_calc builds or loads one
// workbook, puts the request's sheets, names and cells over it, recalculates every formula and leaves the result in
// one buffer that fx_result and fx_result_len give; fx_functions lists the functions Formulon's catalog knows and
// how far it implements each.
//
// Integers are little-endian u32, numbers IEEE-754 binary64, a string a u32 byte length and its UTF-8 bytes.
//
// Request:
//   flags (u32: 1 a file follows, 2 date1904 is given, 4 its value, 8 iteration is given, 16 it is enabled,
//     32 return the file), max_change (f64), max_count (u32);
//   the Excel profile (a string: Formulon's profile id such as mac-365-en_US, src/excel_profile.h);
//   the file (u32 length and bytes);
//   the sheets (u32 count; each a name);
//   the names (u32 count; each the name, the sheet of a local name or an empty string, and the value);
//   for each sheet, in the same order, its cells (u32 count; each row and col (u32, 0-based), a kind (u8) and its
//     payload: 0 empty, 1 number (f64), 2 string, 3 boolean (u8), 4 error (its code as a string), 5 formula
//     (string), 6 legacy array formula (string, then the last row and col of its range, u32)).
//
// Result:
//   a status (u32: 0 calculated; 1 the file does not load, 2 the request cannot be applied, each followed by a
//     message string); when calculated:
//   date1904 (u8);
//   the sheets (u32 count; each a name and its cells, row by row: u32 count; each row and col (u32), a type (u8:
//     0 empty, 1 number with f64, 2 string, 3 boolean with u8, 4 error with its code as a string, 5 anything else),
//     the formula without "=" (string, empty when none), whether it anchors a spill of more than one cell (u8) and
//     then the range's first row, first col, last row and last col (u32));
//   the cells on circular references (u32 count; sheet, row, col as u32);
//   the workbook's defined names (u32 count; each a string);
//   the recalculated file (u32 length and bytes; length 0 unless asked for).
#include <cstdint>
#include <cstdlib>
#include <cstring>
#include <string>
#include <utility>
#include <vector>

#include "c_api/formulon_c.h"

namespace {

std::vector<std::uint8_t> g_result;

class Reader {
 public:
  Reader(const std::uint8_t* p, std::size_t n) : p_(p), n_(n) {}
  bool ok() const { return ok_; }
  std::uint32_t u32() {
    std::uint32_t v = 0;
    take(&v, 4);
    return v;
  }
  std::uint8_t u8() {
    std::uint8_t v = 0;
    take(&v, 1);
    return v;
  }
  double f64() {
    double v = 0;
    take(&v, 8);
    return v;
  }
  std::string str() {
    const std::uint32_t len = u32();
    if (!ok_ || len > n_ - at_) {
      ok_ = false;
      return std::string();
    }
    std::string s(reinterpret_cast<const char*>(p_ + at_), len);
    at_ += len;
    return s;
  }
  const std::uint8_t* bytes(std::uint32_t* len) {
    *len = u32();
    if (!ok_ || *len > n_ - at_) {
      ok_ = false;
      return nullptr;
    }
    const std::uint8_t* b = p_ + at_;
    at_ += *len;
    return b;
  }

 private:
  void take(void* out, std::size_t k) {
    if (!ok_ || k > n_ - at_) {
      ok_ = false;
      return;
    }
    std::memcpy(out, p_ + at_, k);
    at_ += k;
  }
  const std::uint8_t* p_;
  std::size_t n_;
  std::size_t at_ = 0;
  bool ok_ = true;
};

void put_u32(std::uint32_t v) {
  const auto* b = reinterpret_cast<const std::uint8_t*>(&v);
  g_result.insert(g_result.end(), b, b + 4);
}
void put_u8(std::uint8_t v) { g_result.push_back(v); }
void put_f64(double v) {
  const auto* b = reinterpret_cast<const std::uint8_t*>(&v);
  g_result.insert(g_result.end(), b, b + 8);
}
void put_bytes(const void* p, std::size_t n) {
  put_u32(static_cast<std::uint32_t>(n));
  const auto* b = static_cast<const std::uint8_t*>(p);
  g_result.insert(g_result.end(), b, b + n);
}
void put_str(const char* s) { put_bytes(s, s == nullptr ? 0 : std::strlen(s)); }

int fail(std::uint32_t status, const std::string& what) {
  g_result.clear();
  put_u32(status);
  std::string msg = what;
  const char* m = fm_get_last_error_message();
  const char* c = fm_get_last_error_context();
  if (m != nullptr && *m != '\0') {
    msg += ": ";
    msg += m;
  }
  if (c != nullptr && *c != '\0') {
    msg += " (";
    msg += c;
    msg += ")";
  }
  put_str(msg.c_str());
  return static_cast<int>(status);
}

// error_code finds the ordinal whose display name is code (#N/A, #DIV/0!, ...): Formulon's ErrorCode runs from Null
// (0) to Unknown, and fm_get_error_display_name gives each one's text (src/value.h).
bool error_code(const std::string& code, std::int32_t* out) {
  for (std::int32_t i = 0; i < 64; ++i) {
    const char* name = fm_get_error_display_name(i);
    if (name != nullptr && code == name) {
      *out = i;
      return true;
    }
  }
  return false;
}

class Workbook {
 public:
  ~Workbook() {
    if (wb != nullptr) {
      fm_workbook_destroy(wb);
    }
  }
  fm_workbook_t* wb = nullptr;
};

}  // namespace

extern "C" {

__attribute__((export_name("fx_alloc"))) void* fx_alloc(std::uint32_t n) { return std::malloc(n); }

__attribute__((export_name("fx_free"))) void fx_free(void* p) { std::free(p); }

__attribute__((export_name("fx_result"))) const std::uint8_t* fx_result() { return g_result.data(); }

__attribute__((export_name("fx_result_len"))) std::uint32_t fx_result_len() {
  return static_cast<std::uint32_t>(g_result.size());
}

// fx_functions leaves in the result buffer the functions Formulon's catalog knows, as u32 count and for each the name
// and its availability (u8: fm_function_metadata_info_t, 0 a real implementation).
__attribute__((export_name("fx_functions"))) int fx_functions() {
  g_result.clear();
  std::size_t n = 0;
  if (fm_get_function_count(&n) != 0) {
    return fail(2, "function catalog");
  }
  std::vector<std::pair<const char*, std::int32_t>> names;
  for (std::size_t i = 0; i < n; ++i) {
    const char* name = nullptr;
    fm_function_metadata_info_t info = FM_STRUCT_INIT(fm_function_metadata_info_t);
    std::int32_t present = 0;
    if (fm_get_function_name_at(i, &name) == 0 && fm_get_function_metadata(name, &present, &info) == 0 &&
        present != 0) {
      names.emplace_back(name, info.availability);
    }
  }
  put_u32(static_cast<std::uint32_t>(names.size()));
  for (const auto& [name, availability] : names) {
    put_str(name);
    put_u8(static_cast<std::uint8_t>(availability));
  }
  return 0;
}

__attribute__((export_name("fx_calc"))) int fx_calc(const std::uint8_t* req, std::uint32_t len) {
  g_result.clear();
  Reader r(req, len);
  const std::uint32_t flags = r.u32();
  const double max_change = r.f64();
  const std::uint32_t max_count = r.u32();
  const std::string profile = r.str();
  std::uint32_t file_len = 0;
  const std::uint8_t* file = r.bytes(&file_len);
  if (!r.ok()) {
    return fail(2, "truncated request");
  }

  Workbook book;
  const bool has_file = (flags & 1U) != 0;
  if (has_file) {
    fm_load_options_spec_t spec = FM_STRUCT_INIT(fm_load_options_spec_t);
    spec.profile_id = profile.c_str();
    if (fm_workbook_load(file, file_len, &spec, &book.wb) != 0) {
      return fail(1, "load");
    }
  } else if (fm_workbook_create_for_profile(profile.c_str(), &book.wb) != 0) {
    return fail(2, "create");
  }
  if ((flags & 2U) != 0 && fm_workbook_set_date1904(book.wb, (flags & 4U) != 0 ? 1 : 0) != 0) {
    return fail(2, "date1904");
  }
  if ((flags & 8U) != 0) {
    fm_iterative_settings_patch_t patch = FM_STRUCT_INIT(fm_iterative_settings_patch_t);
    patch.enabled_op = FM_PATCH_OP_SET;
    patch.enabled = (flags & 16U) != 0 ? 1 : 0;
    patch.max_iterations_op = FM_PATCH_OP_SET;
    patch.max_iterations = max_count;
    patch.max_change_op = FM_PATCH_OP_SET;
    patch.max_change = max_change;
    if (fm_workbook_update_iterative(book.wb, &patch) != 0) {
      return fail(2, "iteration");
    }
  }

  // Every sheet exists before a formula is set: a reference to a sheet the workbook does not have is read as one to
  // an external workbook (Formulon v0.19.0 fm_sheet_set_formula). The names come next, then the cells.
  const std::uint32_t sheets = r.u32();
  std::vector<std::size_t> indices;
  std::vector<std::string> sheet_names;
  for (std::uint32_t s = 0; s < sheets && r.ok(); ++s) {
    const std::string name = r.str();
    std::size_t index = 0;
    std::int32_t present = 0;
    if (fm_workbook_get_sheet_index(book.wb, name.c_str(), &present, &index) != 0) {
      return fail(2, "sheet " + name);
    }
    if (present == 0) {
      std::size_t count = 0;
      fm_workbook_get_sheet_count(book.wb, &count);
      if (!has_file && s == 0 && count == 1) {
        // The default workbook's one sheet becomes the request's first.
        if (fm_workbook_rename_sheet(book.wb, 0, name.c_str()) != 0) {
          return fail(2, "sheet " + name);
        }
        index = 0;
      } else if (fm_workbook_add_sheet(book.wb, name.c_str(), count, &index) != 0) {
        return fail(2, "sheet " + name);
      }
    }
    indices.push_back(index);
    sheet_names.push_back(name);
  }
  const std::uint32_t names = r.u32();
  for (std::uint32_t i = 0; i < names && r.ok(); ++i) {
    const std::string name = r.str();
    const std::string sheet = r.str();
    const std::string value = r.str();
    fm_defined_name_t dn = FM_STRUCT_INIT(fm_defined_name_t);
    dn.name = name.c_str();
    dn.formula = value.c_str();
    dn.local_sheet_id = FM_DEFINED_NAME_SCOPE_WORKBOOK;
    if (!sheet.empty()) {
      std::size_t index = 0;
      std::int32_t present = 0;
      if (fm_workbook_get_sheet_index(book.wb, sheet.c_str(), &present, &index) != 0 || present == 0) {
        return fail(2, "name " + name + ": no sheet " + sheet);
      }
      dn.local_sheet_id = static_cast<std::int32_t>(index);
    }
    if (fm_workbook_set_defined_name(book.wb, &dn) != 0) {
      return fail(2, "name " + name);
    }
  }
  for (std::size_t s = 0; s < indices.size() && r.ok(); ++s) {
    const std::size_t index = indices[s];
    const std::string& name = sheet_names[s];
    const std::uint32_t cells = r.u32();
    for (std::uint32_t c = 0; c < cells && r.ok(); ++c) {
      const std::uint32_t row = r.u32();
      const std::uint32_t col = r.u32();
      const std::uint8_t kind = r.u8();
      fm_status_t st = 0;
      switch (kind) {
        case 0:
          st = fm_sheet_set_blank(book.wb, index, row, col);
          break;
        case 1:
          st = fm_sheet_set_number(book.wb, index, row, col, r.f64());
          break;
        case 2: {
          const std::string text = r.str();
          st = fm_sheet_set_text(book.wb, index, row, col, text.c_str());
          break;
        }
        case 3:
          st = fm_sheet_set_bool(book.wb, index, row, col, r.u8() != 0 ? 1 : 0);
          break;
        case 4: {
          const std::string code = r.str();
          std::int32_t ordinal = 0;
          if (!error_code(code, &ordinal)) {
            return fail(2, "error value " + code);
          }
          st = fm_sheet_set_error(book.wb, index, row, col, ordinal);
          break;
        }
        case 5: {
          const std::string formula = r.str();
          st = fm_sheet_set_formula(book.wb, index, row, col, formula.c_str());
          break;
        }
        case 6: {
          const std::string formula = r.str();
          fm_cell_rect_t rect{row, col, 0, 0};
          rect.last_row = r.u32();
          rect.last_col = r.u32();
          st = fm_sheet_set_array_formula(book.wb, index, &rect, formula.c_str());
          break;
        }
        default:
          return fail(2, "cell kind");
      }
      if (st != 0) {
        return fail(2, "cell " + std::to_string(row) + "," + std::to_string(col) + " of " + name);
      }
    }
  }
  if (!r.ok()) {
    return fail(2, "truncated request");
  }

  // Excel's full recalculation (Ctrl+Alt+F9) computes every formula whatever the file caches and whatever its
  // calculation mode; reads then give the values of that recalculation (fm_workbook_recalc_full,
  // fm_sheet_get_value).
  if (fm_workbook_recalc_full(book.wb) != 0) {
    return fail(2, "recalculation");
  }

  put_u32(0);
  std::int32_t date1904 = 0;
  fm_workbook_get_date1904(book.wb, &date1904);
  put_u8(date1904 != 0 ? 1 : 0);
  std::size_t count = 0;
  fm_workbook_get_sheet_count(book.wb, &count);
  put_u32(static_cast<std::uint32_t>(count));
  for (std::size_t s = 0; s < count; ++s) {
    const char* name = nullptr;
    fm_workbook_get_sheet_name(book.wb, s, &name);
    put_str(name);
    const std::size_t at = g_result.size();
    put_u32(0);
    std::uint32_t written = 0;
    std::size_t cells = 0;
    fm_sheet_get_cell_count(book.wb, s, &cells);
    for (std::size_t i = 0; i < cells; ++i) {
      std::uint32_t row = 0;
      std::uint32_t col = 0;
      const char* formula = nullptr;
      fm_value_t v{};
      if (fm_sheet_get_cell_at(book.wb, s, i, &row, &col, &formula, &v) != 0) {
        continue;
      }
      if (v.kind == FM_VALUE_KIND_BLANK && formula == nullptr) {
        continue;
      }
      // The value's payload is read-scratch backed: write it before the next read.
      put_u32(row);
      put_u32(col);
      switch (v.kind) {
        case FM_VALUE_KIND_NUMBER:
          put_u8(1);
          put_f64(v.u.number);
          break;
        case FM_VALUE_KIND_TEXT:
          put_u8(2);
          put_str(v.u.text);
          break;
        case FM_VALUE_KIND_BOOL:
          put_u8(3);
          put_u8(v.u.boolean != 0 ? 1 : 0);
          break;
        case FM_VALUE_KIND_ERROR:
          put_u8(4);
          put_str(fm_get_error_display_name(v.u.error_code));
          break;
        case FM_VALUE_KIND_BLANK:
          put_u8(0);
          break;
        default:
          put_u8(5);
          break;
      }
      put_str(formula != nullptr && formula[0] == '=' ? formula + 1 : formula);
      std::int32_t present = 0;
      fm_spill_info_t spill = FM_STRUCT_INIT(fm_spill_info_t);
      if (formula != nullptr && fm_sheet_get_spill(book.wb, s, row, col, &present, &spill) == 0 && present != 0 &&
          spill.blocked == 0 && spill.anchor.row == row && spill.anchor.col == col &&
          (spill.rect.last_row > spill.rect.first_row || spill.rect.last_col > spill.rect.first_col)) {
        // Excel shows no spill range for a one-cell array (the cell metadata of [MS-XLSX] 2.6.30 marks only larger
        // ones).
        put_u8(1);
        put_u32(spill.rect.first_row);
        put_u32(spill.rect.first_col);
        put_u32(spill.rect.last_row);
        put_u32(spill.rect.last_col);
      } else {
        put_u8(0);
      }
      ++written;
    }
    std::memcpy(g_result.data() + at, &written, 4);
  }

  const std::size_t circ_at = g_result.size();
  put_u32(0);
  std::uint32_t circular = 0;
  for (std::size_t s = 0; s < count; ++s) {
    std::size_t n = 0;
    fm_sheet_get_circular_reference_count(book.wb, s, &n);
    for (std::size_t i = 0; i < n; ++i) {
      fm_cell_address_t a{};
      if (fm_sheet_get_circular_reference_at(book.wb, s, i, &a) == 0) {
        put_u32(static_cast<std::uint32_t>(s));
        put_u32(a.row);
        put_u32(a.col);
        ++circular;
      }
    }
  }
  std::memcpy(g_result.data() + circ_at, &circular, 4);

  std::size_t defined = 0;
  fm_workbook_get_defined_name_count(book.wb, &defined);
  const std::size_t names_at = g_result.size();
  put_u32(0);
  std::uint32_t listed = 0;
  for (std::size_t i = 0; i < defined; ++i) {
    fm_defined_name_t dn = FM_STRUCT_INIT(fm_defined_name_t);
    if (fm_workbook_get_defined_name_at(book.wb, i, &dn) == 0 && dn.name != nullptr) {
      put_str(dn.name);
      ++listed;
    }
  }
  std::memcpy(g_result.data() + names_at, &listed, 4);

  if ((flags & 32U) != 0) {
    std::uint8_t* bytes = nullptr;
    std::size_t n = 0;
    if (fm_workbook_save(book.wb, FM_WORKBOOK_FORMAT_XLSX, &bytes, &n) != 0) {
      return fail(2, "save");
    }
    put_bytes(bytes, n);
    fm_buffer_destroy(bytes);
  } else {
    put_u32(0);
  }
  return 0;
}

}  // extern "C"
